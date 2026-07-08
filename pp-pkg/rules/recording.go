// Copyright 2013 The Prometheus Authors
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

package rules

import (
	"context"
	"fmt"
	"net/url"
	"time"

	"github.com/prometheus/common/model" // PP_CHANGES.md: rebuild on cpp
	"go.uber.org/atomic"
	"gopkg.in/yaml.v2"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/model/rulefmt"
	"github.com/prometheus/prometheus/pp-pkg/ruletemplate" // PP_CHANGES.md: rebuild on cpp
	"github.com/prometheus/prometheus/promql"
	"github.com/prometheus/prometheus/promql/parser"
)

// PP_CHANGES.md: rebuild on cpp start
// exprBox wraps a parser.Expr so that it can be stored in an atomic.Value:
// atomic.Value requires the concrete type passed to Store to be identical
// across calls, which a bare parser.Expr cannot guarantee since a
// templated rule's rendered expression may parse to a different concrete
// AST node type on every evaluation. Boxing it behind the fixed *exprBox
// pointer type sidesteps that restriction.
type exprBox struct {
	expr parser.Expr
}

// PP_CHANGES.md: rebuild on cpp end

// A RecordingRule records its vector expression into new timeseries.
type RecordingRule struct {
	name string
	// PP_CHANGES.md: rebuild on cpp start
	// vector holds the rule's current query expression, boxed in an
	// *exprBox and stored in an atomic.Value. For static rules it is
	// written once, at construction. For templated rules, Eval re-renders
	// and re-parses the expression on every evaluation and swaps it in
	// here so that Query, which is called concurrently by the HTTP API,
	// always observes a consistent, fully-formed expression without
	// needing a lock.
	vector atomic.Value
	// labels holds the rule's label names and values. For a templated
	// rule, the values are the raw, unrendered template text (used by
	// String for display purposes); the rendered values used at
	// evaluation time come from labelTmpls instead.
	labels labels.Labels

	// exprTmpl, when non-nil, renders the rule's raw query expression text
	// at every evaluation. It is nil for static (non-templated) rules,
	// which keeps their Eval behaviour byte-for-byte identical to before
	// templating support was added.
	exprTmpl *ruletemplate.Expander
	// labelTmpls holds, for a templated rule, one Expander per label name
	// that renders that label's value at every evaluation. It is built
	// once at load time and never mutated afterwards, so concurrent reads
	// (map iteration) during Eval are safe without additional
	// synchronization. It is nil for static rules and for templated rules
	// with no labels.
	labelTmpls map[string]*ruletemplate.Expander
	// PP_CHANGES.md: rebuild on cpp end

	// The health of the recording rule.
	health *atomic.String
	// Timestamp of last evaluation of the recording rule.
	evaluationTimestamp *atomic.Time
	// The last error seen by the recording rule.
	lastError *atomic.Error
	// Duration of how long it took to evaluate the recording rule.
	evaluationDuration *atomic.Duration

	noDependentRules  *atomic.Bool
	noDependencyRules *atomic.Bool
}

// NewRecordingRule returns a new recording rule.
func NewRecordingRule(name string, vector parser.Expr, lset labels.Labels) *RecordingRule {
	rule := &RecordingRule{
		name:                name,
		labels:              lset,
		health:              atomic.NewString(string(HealthUnknown)),
		evaluationTimestamp: atomic.NewTime(time.Time{}),
		evaluationDuration:  atomic.NewDuration(0),
		lastError:           atomic.NewError(nil),
		noDependentRules:    atomic.NewBool(false),
		noDependencyRules:   atomic.NewBool(false),
	}
	rule.vector.Store(&exprBox{expr: vector}) // PP_CHANGES.md: rebuild on cpp
	return rule
}

// PP_CHANGES.md: rebuild on cpp start

// NewTemplatedRecordingRule returns a new recording rule whose query
// expression and label values are Go templates, rendered again at every
// evaluation instead of being fixed at load time; the record name itself
// is never templated.
//
// exprTmpl renders the rule's expression text; labelTmpls renders each of
// the rule's label values and is keyed by label name. initialExpr is the
// result of rendering and parsing exprTmpl once at load time (see
// Manager.LoadGroups), so that Query returns a valid expression even
// before the rule's first evaluation. lset carries the rule's label names
// together with their raw, unrendered template text, which String uses for
// display.
func NewTemplatedRecordingRule(name string, initialExpr parser.Expr, exprTmpl *ruletemplate.Expander, lset labels.Labels, labelTmpls map[string]*ruletemplate.Expander) *RecordingRule {
	rule := &RecordingRule{
		name:                name,
		labels:              lset,
		exprTmpl:            exprTmpl,
		labelTmpls:          labelTmpls,
		health:              atomic.NewString(string(HealthUnknown)),
		evaluationTimestamp: atomic.NewTime(time.Time{}),
		evaluationDuration:  atomic.NewDuration(0),
		lastError:           atomic.NewError(nil),
		noDependentRules:    atomic.NewBool(false),
		noDependencyRules:   atomic.NewBool(false),
	}
	rule.vector.Store(&exprBox{expr: initialExpr})
	return rule
}

// PP_CHANGES.md: rebuild on cpp end

// Name returns the rule name.
func (rule *RecordingRule) Name() string {
	return rule.name
}

// Query returns the rule's current query expression. For a templated rule
// this is the result of the most recent successful render; before the
// rule's first evaluation, it is the expression rendered at load time.
func (rule *RecordingRule) Query() parser.Expr {
	return rule.vector.Load().(*exprBox).expr // PP_CHANGES.md: rebuild on cpp
}

// PP_CHANGES.md: rebuild on cpp start

// Templated reports whether the rule's expression and label values are Go
// templates that get re-rendered at every evaluation, rather than fixed
// PromQL/label values parsed once at load time.
func (rule *RecordingRule) Templated() bool {
	return rule.exprTmpl != nil
}

// PP_CHANGES.md: rebuild on cpp end

// Labels returns the rule labels. For a templated rule these are the raw,
// unrendered template values; see Templated.
func (rule *RecordingRule) Labels() labels.Labels {
	return rule.labels
}

// Eval evaluates the rule and then overrides the metric names and labels accordingly.
//
// For a templated rule (see Templated), Eval first re-renders the rule's
// expression template and parses the result as PromQL, storing it so that
// Query observes it too, then renders each of the rule's label value
// templates once (there is no per-sample template context available, since
// the render is not scoped to any single result sample). A label value that
// renders to the empty string is dropped from the resulting series: below,
// labels.Builder.Set treats setting a label to "" the same as deleting it,
// so an empty rendered value simply removes that label rather than being
// recorded as-is.
func (rule *RecordingRule) Eval(ctx context.Context, queryOffset time.Duration, ts time.Time, query QueryFunc, _ *url.URL, limit int) (promql.Vector, error) {
	// PP_CHANGES.md: rebuild on cpp start
	queryExpr := rule.Query()
	if rule.Templated() {
		rendered, err := rule.exprTmpl.Render(ctx)
		if err != nil {
			return nil, fmt.Errorf("rule %q: rendering expression template: %w", rule.name, err)
		}

		parsed, err := parser.ParseExpr(rendered)
		if err != nil {
			return nil, fmt.Errorf("rule %q: parsing rendered expression %q: %w", rule.name, rendered, err)
		}

		rule.vector.Store(&exprBox{expr: parsed})
		queryExpr = parsed
	}
	// PP_CHANGES.md: rebuild on cpp end

	// The rule-origin context is attached only now, once rule.Query() (via
	// queryExpr above, for a templated rule) reflects the expression that
	// is about to be executed: NewRuleDetail snapshots rule.Query() at the
	// time it is called, so building the origin context any earlier, in
	// particular before the render above, would leave
	// FromOriginContext(ctx).Query pointing at the previous evaluation's
	// expression while query below executes the newly rendered one.
	ctx = NewOriginContext(ctx, NewRuleDetail(rule)) // PP_CHANGES.md: rebuild on cpp

	vector, err := query(ctx, queryExpr.String(), ts.Add(-queryOffset))
	if err != nil {
		return nil, err
	}

	// Render every templated label's value once per evaluation; a static
	// rule has no entries in labelTmpls, so renderedLabels stays empty and
	// the sample loop below falls back to the label's static value,
	// leaving static-rule behaviour unchanged.
	renderedLabels := make(map[string]string, len(rule.labelTmpls))
	for name, tmpl := range rule.labelTmpls {
		rendered, err := tmpl.Render(ctx)
		if err != nil {
			return nil, fmt.Errorf("rule %q: rendering label %q template: %w", rule.name, name, err)
		}
		if rendered != "" && !model.LabelValue(rendered).IsValid() {
			return nil, fmt.Errorf("rule %q: label %q: rendered value %q is not a valid label value", rule.name, name, rendered)
		}
		renderedLabels[name] = rendered
	}
	// PP_CHANGES.md: rebuild on cpp end

	// Override the metric name and labels.
	lb := labels.NewBuilder(labels.EmptyLabels())

	for i := range vector {
		sample := &vector[i]

		lb.Reset(sample.Metric)
		lb.Set(labels.MetricName, rule.name)

		rule.labels.Range(func(l labels.Label) {
			// PP_CHANGES.md: rebuild on cpp start
			value := l.Value
			if rendered, ok := renderedLabels[l.Name]; ok {
				value = rendered
			}
			lb.Set(l.Name, value)
			// PP_CHANGES.md: rebuild on cpp end
		})

		sample.Metric = lb.Labels()
	}

	// Check that the rule does not produce identical metrics after applying
	// labels.
	if vector.ContainsSameLabelset() {
		return nil, fmt.Errorf("vector contains metrics with the same labelset after applying rule labels")
	}

	numSeries := len(vector)
	if limit > 0 && numSeries > limit {
		return nil, fmt.Errorf("exceeded limit of %d with %d series", limit, numSeries)
	}

	rule.SetHealth(HealthGood)
	rule.SetLastError(err)
	return vector, nil
}

// String returns a YAML representation of the rule. For a templated rule,
// the raw, unrendered template text is marshaled for both the expression
// and the label values, rather than the most recently rendered ones,
// together with 'template: true'.
func (rule *RecordingRule) String() string {
	// PP_CHANGES.md: rebuild on cpp start
	expr := rule.Query().String()
	r := rulefmt.Rule{
		Record: rule.name,
		Expr:   expr,
		Labels: rule.labels.Map(),
	}
	if rule.Templated() {
		expr = rule.exprTmpl.Raw()
		r.Expr = expr
		// rulefmt.Rule.Template is a *bool so that an explicit
		// 'template: false' rule-level override can be told apart from an
		// unset field that inherits the owning group's default (see
		// rulefmt.RuleNode.Templated); String always marshals a concrete,
		// non-nil rule, so it sets the pointer only when true, keeping the
		// field omitted for a non-templated rule exactly as before.
		templated := true
		r.Template = &templated
	}
	// PP_CHANGES.md: rebuild on cpp end

	byt, err := yaml.Marshal(r)
	if err != nil {
		return fmt.Sprintf("error marshaling recording rule: %q", err.Error())
	}

	return string(byt)
}

// SetEvaluationDuration updates evaluationDuration to the time in seconds it took to evaluate the rule on its last evaluation.
func (rule *RecordingRule) SetEvaluationDuration(dur time.Duration) {
	rule.evaluationDuration.Store(dur)
}

// SetLastError sets the current error seen by the recording rule.
func (rule *RecordingRule) SetLastError(err error) {
	rule.lastError.Store(err)
}

// LastError returns the last error seen by the recording rule.
func (rule *RecordingRule) LastError() error {
	return rule.lastError.Load()
}

// SetHealth sets the current health of the recording rule.
func (rule *RecordingRule) SetHealth(health RuleHealth) {
	rule.health.Store(string(health))
}

// Health returns the current health of the recording rule.
func (rule *RecordingRule) Health() RuleHealth {
	return RuleHealth(rule.health.Load())
}

// GetEvaluationDuration returns the time in seconds it took to evaluate the recording rule.
func (rule *RecordingRule) GetEvaluationDuration() time.Duration {
	return rule.evaluationDuration.Load()
}

// SetEvaluationTimestamp updates evaluationTimestamp to the timestamp of when the rule was last evaluated.
func (rule *RecordingRule) SetEvaluationTimestamp(ts time.Time) {
	rule.evaluationTimestamp.Store(ts)
}

// GetEvaluationTimestamp returns the time the evaluation took place.
func (rule *RecordingRule) GetEvaluationTimestamp() time.Time {
	return rule.evaluationTimestamp.Load()
}

func (rule *RecordingRule) SetNoDependentRules(noDependentRules bool) {
	rule.noDependentRules.Store(noDependentRules)
}

func (rule *RecordingRule) NoDependentRules() bool {
	return rule.noDependentRules.Load()
}

func (rule *RecordingRule) SetNoDependencyRules(noDependencyRules bool) {
	rule.noDependencyRules.Store(noDependencyRules)
}

func (rule *RecordingRule) NoDependencyRules() bool {
	return rule.noDependencyRules.Load()
}
