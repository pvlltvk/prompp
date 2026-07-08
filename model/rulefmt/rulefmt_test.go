// Copyright 2017 The Prometheus Authors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package rulefmt

import (
	"errors"
	"io"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestParseFileSuccess(t *testing.T) {
	_, errs := ParseFile("testdata/test.yaml")
	require.Empty(t, errs, "unexpected errors parsing file")
}

func TestParseFileFailure(t *testing.T) {
	table := []struct {
		filename string
		errMsg   string
	}{
		{
			filename: "duplicate_grp.bad.yaml",
			errMsg:   "groupname: \"yolo\" is repeated in the same file",
		},
		{
			filename: "bad_expr.bad.yaml",
			errMsg:   "parse error",
		},
		{
			filename: "record_and_alert.bad.yaml",
			errMsg:   "only one of 'record' and 'alert' must be set",
		},
		{
			filename: "no_rec_alert.bad.yaml",
			errMsg:   "one of 'record' or 'alert' must be set",
		},
		{
			filename: "noexpr.bad.yaml",
			errMsg:   "field 'expr' must be set in rule",
		},
		{
			filename: "bad_lname.bad.yaml",
			errMsg:   "invalid label name",
		},
		{
			filename: "bad_annotation.bad.yaml",
			errMsg:   "invalid annotation name",
		},
		{
			filename: "invalid_record_name.bad.yaml",
			errMsg:   "invalid recording rule name",
		},
		{
			filename: "bad_field.bad.yaml",
			errMsg:   "field annotation not found",
		},
		{
			filename: "invalid_label_name.bad.yaml",
			errMsg:   "invalid label name",
		},
		{
			filename: "record_and_for.bad.yaml",
			errMsg:   "invalid field 'for' in recording rule",
		},
		{
			filename: "record_and_keep_firing_for.bad.yaml",
			errMsg:   "invalid field 'keep_firing_for' in recording rule",
		},
		{
			filename: "template_missing_flag.bad.yaml",
			errMsg:   "could not parse expression",
		},
		{
			filename: "template_alert_not_allowed.bad.yaml",
			errMsg:   "field 'template' is only supported for recording rules",
		},
		{
			filename: "template_syntax_error.bad.yaml",
			errMsg:   "could not parse templated expression",
		},
		{
			filename: "template_label_syntax_error.bad.yaml",
			errMsg:   `label "environment": could not parse templated value`,
		},
		{
			// An explicit rule-level 'template: false' inside a
			// 'template: true' group must be honored: this rule's expr is
			// then validated as plain PromQL rather than a Go template, and
			// '{{ env "FOO" }}' is not valid PromQL, so this proves the
			// override actually took effect rather than being silently
			// ignored in favor of the group's default.
			filename: "template_group_override_false.bad.yaml",
			errMsg:   "could not parse expression",
		},
	}

	for _, c := range table {
		_, errs := ParseFile(filepath.Join("testdata", c.filename))
		require.NotNil(t, errs, "Expected error parsing %s but got none", c.filename)
		require.Error(t, errs[0])
		require.Containsf(t, errs[0].Error(), c.errMsg, "Expected error for %s.", c.filename)
	}
}

// TestGoTemplateRecordingRulesSuccess checks that opt-in Go-template recording
// rules, whether enabled at the rule level or via the group-level default,
// pass validation.
func TestGoTemplateRecordingRulesSuccess(t *testing.T) {
	for _, filename := range []string{
		"template_recording.good.yaml",
		"template_group_default.good.yaml",
		"template_group_override_false.good.yaml",
	} {
		t.Run(filename, func(t *testing.T) {
			rgs, errs := ParseFile(filepath.Join("testdata", filename))
			require.Empty(t, errs, "unexpected errors parsing %s", filename)
			require.NotNil(t, rgs)
		})
	}
}

// TestValidateGoTemplateSyntax exercises the load-time Go template syntax
// checker directly. It parses against the same function map used at
// evaluation time (see validateGoTemplateSyntax), so a call to a function
// that is not registered there is now rejected here too, at check time,
// rather than only failing later when pp-pkg/ruletemplate.New constructs
// the rule's real Expander.
func TestValidateGoTemplateSyntax(t *testing.T) {
	tests := []struct {
		name    string
		text    string
		wantErr bool
	}{
		{
			name: "plain string",
			text: "no templating here",
		},
		{
			name: "known field access",
			text: `up{job="{{ .Job }}"}`,
		},
		{
			name: "call to a known runtime function (env)",
			text: `{{ env "JOB" }}`,
		},
		{
			name: "call to a known runtime function (upper, sprig)",
			text: `{{ "job" | upper }}`,
		},
		{
			name: "call to a known runtime function (readFile)",
			text: `{{ readFile "/etc/hostname" }}`,
		},
		{
			name: "call to a known runtime function (regexReplaceAll)",
			text: `{{ regexReplaceAll "a" "b" "abc" }}`,
		},
		{
			name: "call to a known runtime function (fail, sprig)",
			text: `{{ fail "boom" }}`,
		},
		{
			name:    "call to an unknown function",
			text:    `{{ nosuchfunc }}`,
			wantErr: true,
		},
		{
			name:    "unclosed action",
			text:    `up{job="{{ .Job }"}`,
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateGoTemplateSyntax(tt.text)
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

// TestRuleTemplateFieldRoundTrip checks that the 'template' field on the
// marshaling Rule struct survives a YAML round trip, for all three of its
// states: unset (nil, inherits the owning group's default), explicitly
// true, and explicitly false (opts out of a group's 'template: true'
// default).
func TestRuleTemplateFieldRoundTrip(t *testing.T) {
	trueVal, falseVal := true, false

	in := Rule{
		Record:   "my:requests:rate5m",
		Expr:     `sum(rate(http_requests_total{job="{{ env "JOB" }}"}[5m]))`,
		Template: &trueVal,
		Labels:   map[string]string{"environment": `{{ env "ENVIRONMENT" }}`},
	}

	out, err := yaml.Marshal(in)
	require.NoError(t, err)
	require.Contains(t, string(out), "template: true")

	var roundTripped Rule
	require.NoError(t, yaml.Unmarshal(out, &roundTripped))
	require.Equal(t, in, roundTripped)

	// An explicit 'template: false' (an override of a group's
	// 'template: true' default) must round-trip too, distinctly from the
	// field being left unset entirely.
	explicitlyStatic := Rule{Record: "my:requests:rate5m", Expr: "up", Template: &falseVal}
	out, err = yaml.Marshal(explicitlyStatic)
	require.NoError(t, err)
	require.Contains(t, string(out), "template: false")

	roundTripped = Rule{}
	require.NoError(t, yaml.Unmarshal(out, &roundTripped))
	require.Equal(t, explicitlyStatic, roundTripped)

	// A rule that doesn't opt in (or out) of templating should omit the
	// field, distinctly from an explicit 'template: false'.
	notTemplated := Rule{Record: "my:requests:rate5m", Expr: "up"}
	out, err = yaml.Marshal(notTemplated)
	require.NoError(t, err)
	require.NotContains(t, string(out), "template")
}

func TestTemplateParsing(t *testing.T) {
	tests := []struct {
		ruleString string
		shouldPass bool
	}{
		{
			ruleString: `
groups:
- name: example
  rules:
  - alert: InstanceDown
    expr: up == 0
    for: 5m
    labels:
      severity: "page"
    annotations:
      summary: "Instance {{ $labels.instance }} down"
`,
			shouldPass: true,
		},
		{
			// `$label` instead of `$labels`.
			ruleString: `
groups:
- name: example
  rules:
  - alert: InstanceDown
    expr: up == 0
    for: 5m
    labels:
      severity: "page"
    annotations:
      summary: "Instance {{ $label.instance }} down"
`,
			shouldPass: false,
		},
		{
			// `$this_is_wrong`.
			ruleString: `
groups:
- name: example
  rules:
  - alert: InstanceDown
    expr: up == 0
    for: 5m
    labels:
      severity: "{{$this_is_wrong}}"
    annotations:
      summary: "Instance {{ $labels.instance }} down"
`,
			shouldPass: false,
		},
		{
			// `$labels.quantile * 100`.
			ruleString: `
groups:
- name: example
  rules:
  - alert: InstanceDown
    expr: up == 0
    for: 5m
    labels:
      severity: "page"
    annotations:
      summary: "Instance {{ $labels.instance }} down"
      description: "{{$labels.quantile * 100}}"
`,
			shouldPass: false,
		},
	}

	for _, tst := range tests {
		rgs, errs := Parse([]byte(tst.ruleString))
		require.NotNil(t, rgs, "Rule parsing, rule=\n"+tst.ruleString)
		passed := (tst.shouldPass && len(errs) == 0) || (!tst.shouldPass && len(errs) > 0)
		require.True(t, passed, "Rule validation failed, rule=\n"+tst.ruleString)
	}
}

func TestUniqueErrorNodes(t *testing.T) {
	group := `
groups:
- name: example
  rules:
  - alert: InstanceDown
    expr: up ===== 0
    for: 5m
    labels:
      severity: "page"
    annotations:
      summary: "Instance {{ $labels.instance }} down"
  - alert: InstanceUp
    expr: up ===== 1
    for: 5m
    labels:
      severity: "page"
    annotations:
      summary: "Instance {{ $labels.instance }} up"
`
	_, errs := Parse([]byte(group))
	require.Len(t, errs, 2, "Expected two errors")
	var err00 *Error
	require.ErrorAs(t, errs[0], &err00)
	err0 := err00.Err.node
	var err01 *Error
	require.ErrorAs(t, errs[1], &err01)
	err1 := err01.Err.node
	require.NotEqual(t, err0, err1, "Error nodes should not be the same")
}

func TestError(t *testing.T) {
	tests := []struct {
		name  string
		error *Error
		want  string
	}{
		{
			name: "with alternative node provided in WrappedError",
			error: &Error{
				Group:    "some group",
				Rule:     1,
				RuleName: "some rule name",
				Err: WrappedError{
					err: errors.New("some error"),
					node: &yaml.Node{
						Line:   10,
						Column: 20,
					},
					nodeAlt: &yaml.Node{
						Line:   11,
						Column: 21,
					},
				},
			},
			want: `10:20: 11:21: group "some group", rule 1, "some rule name": some error`,
		},
		{
			name: "with node provided in WrappedError",
			error: &Error{
				Group:    "some group",
				Rule:     1,
				RuleName: "some rule name",
				Err: WrappedError{
					err: errors.New("some error"),
					node: &yaml.Node{
						Line:   10,
						Column: 20,
					},
				},
			},
			want: `10:20: group "some group", rule 1, "some rule name": some error`,
		},
		{
			name: "with only err provided in WrappedError",
			error: &Error{
				Group:    "some group",
				Rule:     1,
				RuleName: "some rule name",
				Err: WrappedError{
					err: errors.New("some error"),
				},
			},
			want: `group "some group", rule 1, "some rule name": some error`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.error.Error()
			require.Equal(t, tt.want, got)
		})
	}
}

func TestWrappedError(t *testing.T) {
	tests := []struct {
		name         string
		wrappedError *WrappedError
		want         string
	}{
		{
			name: "with alternative node provided",
			wrappedError: &WrappedError{
				err: errors.New("some error"),
				node: &yaml.Node{
					Line:   10,
					Column: 20,
				},
				nodeAlt: &yaml.Node{
					Line:   11,
					Column: 21,
				},
			},
			want: `10:20: 11:21: some error`,
		},
		{
			name: "with node provided",
			wrappedError: &WrappedError{
				err: errors.New("some error"),
				node: &yaml.Node{
					Line:   10,
					Column: 20,
				},
			},
			want: `10:20: some error`,
		},
		{
			name: "with only err provided",
			wrappedError: &WrappedError{
				err: errors.New("some error"),
			},
			want: `some error`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.wrappedError.Error()
			require.Equal(t, tt.want, got)
		})
	}
}

func TestErrorUnwrap(t *testing.T) {
	err1 := errors.New("test error")

	tests := []struct {
		wrappedError   *Error
		unwrappedError error
	}{
		{
			wrappedError:   &Error{Err: WrappedError{err: err1}},
			unwrappedError: err1,
		},
		{
			wrappedError:   &Error{Err: WrappedError{err: io.ErrClosedPipe}},
			unwrappedError: io.ErrClosedPipe,
		},
	}

	for _, tt := range tests {
		t.Run(tt.wrappedError.Error(), func(t *testing.T) {
			require.ErrorIs(t, tt.wrappedError, tt.unwrappedError)
		})
	}
}
