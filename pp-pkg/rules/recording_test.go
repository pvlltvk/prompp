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
	"testing"
	"time"

	"github.com/go-kit/log"
	"github.com/stretchr/testify/require"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/model/timestamp"
	"github.com/prometheus/prometheus/pp-pkg/ruletemplate"
	"github.com/prometheus/prometheus/promql"
	"github.com/prometheus/prometheus/promql/parser"
	"github.com/prometheus/prometheus/promql/promqltest"
	"github.com/prometheus/prometheus/util/teststorage"
	"github.com/prometheus/prometheus/util/testutil"
)

var (
	ruleEvaluationTime       = time.Unix(0, 0).UTC()
	exprWithMetricName, _    = parser.ParseExpr(`sort(metric)`)
	exprWithoutMetricName, _ = parser.ParseExpr(`sort(metric + metric)`)
)

var ruleEvalTestScenarios = []struct {
	name       string
	ruleLabels labels.Labels
	expr       parser.Expr
	expected   promql.Vector
}{
	{
		name:       "no labels in recording rule, metric name in query result",
		ruleLabels: labels.EmptyLabels(),
		expr:       exprWithMetricName,
		expected: promql.Vector{
			promql.Sample{
				Metric: labels.FromStrings("__name__", "test_rule", "label_a", "1", "label_b", "3"),
				F:      1,
				T:      timestamp.FromTime(ruleEvaluationTime),
			},
			promql.Sample{
				Metric: labels.FromStrings("__name__", "test_rule", "label_a", "2", "label_b", "4"),
				F:      10,
				T:      timestamp.FromTime(ruleEvaluationTime),
			},
		},
	},
	{
		name:       "only new labels in recording rule, metric name in query result",
		ruleLabels: labels.FromStrings("extra_from_rule", "foo"),
		expr:       exprWithMetricName,
		expected: promql.Vector{
			promql.Sample{
				Metric: labels.FromStrings("__name__", "test_rule", "label_a", "1", "label_b", "3", "extra_from_rule", "foo"),
				F:      1,
				T:      timestamp.FromTime(ruleEvaluationTime),
			},
			promql.Sample{
				Metric: labels.FromStrings("__name__", "test_rule", "label_a", "2", "label_b", "4", "extra_from_rule", "foo"),
				F:      10,
				T:      timestamp.FromTime(ruleEvaluationTime),
			},
		},
	},
	{
		name:       "some replacement labels in recording rule, metric name in query result",
		ruleLabels: labels.FromStrings("label_a", "from_rule"),
		expr:       exprWithMetricName,
		expected: promql.Vector{
			promql.Sample{
				Metric: labels.FromStrings("__name__", "test_rule", "label_a", "from_rule", "label_b", "3"),
				F:      1,
				T:      timestamp.FromTime(ruleEvaluationTime),
			},
			promql.Sample{
				Metric: labels.FromStrings("__name__", "test_rule", "label_a", "from_rule", "label_b", "4"),
				F:      10,
				T:      timestamp.FromTime(ruleEvaluationTime),
			},
		},
	},
	{
		name:       "no labels in recording rule, no metric name in query result",
		ruleLabels: labels.EmptyLabels(),
		expr:       exprWithoutMetricName,
		expected: promql.Vector{
			promql.Sample{
				Metric: labels.FromStrings("__name__", "test_rule", "label_a", "1", "label_b", "3"),
				F:      2,
				T:      timestamp.FromTime(ruleEvaluationTime),
			},
			promql.Sample{
				Metric: labels.FromStrings("__name__", "test_rule", "label_a", "2", "label_b", "4"),
				F:      20,
				T:      timestamp.FromTime(ruleEvaluationTime),
			},
		},
	},
}

func setUpRuleEvalTest(t require.TestingT) *teststorage.TestStorage {
	return promqltest.LoadedStorage(t, `
		load 1m
			metric{label_a="1",label_b="3"} 1
			metric{label_a="2",label_b="4"} 10
	`)
}

func TestRuleEval(t *testing.T) {
	storage := setUpRuleEvalTest(t)
	t.Cleanup(func() { storage.Close() })

	ng := testEngine(t)
	for _, scenario := range ruleEvalTestScenarios {
		t.Run(scenario.name, func(t *testing.T) {
			rule := NewRecordingRule("test_rule", scenario.expr, scenario.ruleLabels)
			result, err := rule.Eval(context.TODO(), 0, ruleEvaluationTime, EngineQueryFunc(ng, storage), nil, 0)
			require.NoError(t, err)
			testutil.RequireEqual(t, scenario.expected, result)
		})
	}
}

func BenchmarkRuleEval(b *testing.B) {
	storage := setUpRuleEvalTest(b)
	b.Cleanup(func() { storage.Close() })

	ng := testEngine(b)
	for _, scenario := range ruleEvalTestScenarios {
		b.Run(scenario.name, func(b *testing.B) {
			rule := NewRecordingRule("test_rule", scenario.expr, scenario.ruleLabels)

			b.ResetTimer()

			for i := 0; i < b.N; i++ {
				_, err := rule.Eval(context.TODO(), 0, ruleEvaluationTime, EngineQueryFunc(ng, storage), nil, 0)
				if err != nil {
					require.NoError(b, err)
				}
			}
		})
	}
}

// TestRuleEvalDuplicate tests for duplicate labels in recorded metrics, see #5529.
func TestRuleEvalDuplicate(t *testing.T) {
	storage := teststorage.New(t)
	defer storage.Close()

	opts := promql.EngineOpts{
		Logger:     nil,
		Reg:        nil,
		MaxSamples: 10,
		Timeout:    10 * time.Second,
	}

	engine := promqltest.NewTestEngineWithOpts(t, opts)
	ctx, cancelCtx := context.WithCancel(context.Background())
	defer cancelCtx()

	now := time.Now()

	expr, _ := parser.ParseExpr(`vector(0) or label_replace(vector(0),"test","x","","")`)
	rule := NewRecordingRule("foo", expr, labels.FromStrings("test", "test"))
	_, err := rule.Eval(ctx, 0, now, EngineQueryFunc(engine, storage), nil, 0)
	require.Error(t, err)
	require.EqualError(t, err, "vector contains metrics with the same labelset after applying rule labels")
}

func TestRecordingRuleLimit(t *testing.T) {
	storage := promqltest.LoadedStorage(t, `
		load 1m
			metric{label="1"} 1
			metric{label="2"} 1
	`)
	t.Cleanup(func() { storage.Close() })

	tests := []struct {
		limit int
		err   string
	}{
		{
			limit: 0,
		},
		{
			limit: -1,
		},
		{
			limit: 2,
		},
		{
			limit: 1,
			err:   "exceeded limit of 1 with 2 series",
		},
	}

	expr, _ := parser.ParseExpr(`metric > 0`)
	rule := NewRecordingRule(
		"foo",
		expr,
		labels.FromStrings("test", "test"),
	)

	ng := testEngine(t)
	evalTime := time.Unix(0, 0)

	for _, test := range tests {
		switch _, err := rule.Eval(context.TODO(), 0, evalTime, EngineQueryFunc(ng, storage), nil, test.limit); {
		case err != nil:
			require.EqualError(t, err, test.err)
		case test.err != "":
			t.Errorf("Expected error %s, got none", test.err)
		}
	}
}

// TestRecordingEvalWithOrigin checks that the recording rule details are passed through the context.
func TestRecordingEvalWithOrigin(t *testing.T) {
	ctx := context.Background()
	now := time.Now()

	const (
		name  = "my-recording-rule"
		query = `count(metric{foo="bar"})`
	)

	var (
		detail RuleDetail
		lbs    = labels.FromStrings("foo", "bar")
	)

	expr, err := parser.ParseExpr(query)
	require.NoError(t, err)

	rule := NewRecordingRule(name, expr, lbs)
	_, err = rule.Eval(ctx, 0, now, func(ctx context.Context, qs string, _ time.Time) (promql.Vector, error) {
		detail = FromOriginContext(ctx)
		return nil, nil
	}, nil, 0)

	require.NoError(t, err)
	require.Equal(t, detail, NewRuleDetail(rule))
}

// TestTemplatedRecordingRuleEvalWithOrigin checks that, for a templated
// rule, the rule-origin context Eval attaches for the query call reflects
// the expression that was just rendered for this evaluation, not the
// expression from the rule's load-time initial render or a previous
// evaluation.
func TestTemplatedRecordingRuleEvalWithOrigin(t *testing.T) {
	ctx := context.Background()

	t.Setenv("PP_TEST_SCALE", "2")

	exprTmpl := newTestExpander(t, "templated_rule", `sort(metric) * {{ env "PP_TEST_SCALE" }}`)
	initialExpr, err := parser.ParseExpr("sort(metric) * 1")
	require.NoError(t, err)

	rule := NewTemplatedRecordingRule("templated_rule", initialExpr, exprTmpl, labels.EmptyLabels(), nil)

	var detail RuleDetail
	_, err = rule.Eval(ctx, 0, ruleEvaluationTime, func(ctx context.Context, _ string, _ time.Time) (promql.Vector, error) {
		detail = FromOriginContext(ctx)
		return nil, nil
	}, nil, 0)
	require.NoError(t, err)

	wantExpr, err := parser.ParseExpr("sort(metric) * 2")
	require.NoError(t, err)
	require.Equal(t, wantExpr.String(), detail.Query, "origin context should carry the just-rendered expression")
	require.NotEqual(t, initialExpr.String(), detail.Query, "origin context should not carry the load-time initial render")
}

func TestRecordingRule_SetNoDependentRules(t *testing.T) {
	rule := NewRecordingRule("1", &parser.NumberLiteral{Val: 1}, labels.EmptyLabels())
	require.False(t, rule.NoDependentRules())

	rule.SetNoDependentRules(false)
	require.False(t, rule.NoDependentRules())

	rule.SetNoDependentRules(true)
	require.True(t, rule.NoDependentRules())
}

// newTestExpander compiles text as a ruletemplate.Expander for use in
// templated recording rule tests, failing the test on a syntax error.
func newTestExpander(t *testing.T, name, text string) *ruletemplate.Expander {
	t.Helper()
	e, err := ruletemplate.New(name, text, 0, log.NewNopLogger())
	require.NoError(t, err)
	return e
}

// TestTemplatedRecordingRuleEval checks the happy path of a templated
// recording rule: both its expression and one of its labels are Go
// templates rendered from an environment variable, and Eval renders them,
// parses the rendered expression, executes it, and stores the rendered
// expression so Query reflects it.
func TestTemplatedRecordingRuleEval(t *testing.T) {
	storage := setUpRuleEvalTest(t)
	t.Cleanup(func() { storage.Close() })

	ng := testEngine(t)

	t.Setenv("PP_TEST_SCALE", "2")
	t.Setenv("PP_TEST_DC", "fra1")

	exprTmpl := newTestExpander(t, "templated_rule", `sort(metric) * {{ env "PP_TEST_SCALE" }}`)
	initialExpr, err := parser.ParseExpr("sort(metric) * 1")
	require.NoError(t, err)

	labelTmpls := map[string]*ruletemplate.Expander{
		"dc": newTestExpander(t, "templated_rule/dc", `{{ env "PP_TEST_DC" }}`),
	}
	lset := labels.FromStrings("dc", `{{ env "PP_TEST_DC" }}`)

	rule := NewTemplatedRecordingRule("templated_rule", initialExpr, exprTmpl, lset, labelTmpls)
	require.True(t, rule.Templated())

	result, err := rule.Eval(context.Background(), 0, ruleEvaluationTime, EngineQueryFunc(ng, storage), nil, 0)
	require.NoError(t, err)

	// The rendered expression is a binary operation, so the engine marks
	// the resulting samples with DropName; Eval passes that through
	// unchanged, as it does for static rules.
	expected := promql.Vector{
		promql.Sample{
			Metric:   labels.FromStrings("__name__", "templated_rule", "label_a", "1", "label_b", "3", "dc", "fra1"),
			F:        2,
			T:        timestamp.FromTime(ruleEvaluationTime),
			DropName: true,
		},
		promql.Sample{
			Metric:   labels.FromStrings("__name__", "templated_rule", "label_a", "2", "label_b", "4", "dc", "fra1"),
			F:        20,
			T:        timestamp.FromTime(ruleEvaluationTime),
			DropName: true,
		},
	}
	testutil.RequireEqual(t, expected, result)

	wantExpr, err := parser.ParseExpr("sort(metric) * 2")
	require.NoError(t, err)
	require.Equal(t, wantExpr.String(), rule.Query().String())
}

// TestTemplatedRecordingRuleEvalRenderError checks that Eval surfaces an
// error, without evaluating the query, when the expression template fails
// to render.
func TestTemplatedRecordingRuleEvalRenderError(t *testing.T) {
	storage := setUpRuleEvalTest(t)
	t.Cleanup(func() { storage.Close() })

	ng := testEngine(t)

	exprTmpl := newTestExpander(t, "templated_rule", `{{ fail "boom" }}`)
	initialExpr, err := parser.ParseExpr("1")
	require.NoError(t, err)

	rule := NewTemplatedRecordingRule("templated_rule", initialExpr, exprTmpl, labels.EmptyLabels(), nil)

	_, err = rule.Eval(context.Background(), 0, ruleEvaluationTime, EngineQueryFunc(ng, storage), nil, 0)
	require.Error(t, err)
	require.ErrorContains(t, err, "boom")
}

// TestTemplatedRecordingRuleEvalInvalidPromQL checks that Eval surfaces an
// error when the expression template renders successfully but the result
// is not valid PromQL.
func TestTemplatedRecordingRuleEvalInvalidPromQL(t *testing.T) {
	storage := setUpRuleEvalTest(t)
	t.Cleanup(func() { storage.Close() })

	ng := testEngine(t)

	// The template itself is syntactically valid and renders successfully;
	// its rendered text is simply not a valid PromQL expression.
	exprTmpl := newTestExpander(t, "templated_rule", `sum(`)
	initialExpr, err := parser.ParseExpr("1")
	require.NoError(t, err)

	rule := NewTemplatedRecordingRule("templated_rule", initialExpr, exprTmpl, labels.EmptyLabels(), nil)

	_, err = rule.Eval(context.Background(), 0, ruleEvaluationTime, EngineQueryFunc(ng, storage), nil, 0)
	require.Error(t, err)
}

// TestTemplatedRecordingRuleEvalLabelRenderError checks that Eval surfaces
// an error when the expression template renders and parses successfully,
// and the query executes, but one of the label templates fails to render.
func TestTemplatedRecordingRuleEvalLabelRenderError(t *testing.T) {
	storage := setUpRuleEvalTest(t)
	t.Cleanup(func() { storage.Close() })

	ng := testEngine(t)

	exprTmpl := newTestExpander(t, "templated_rule", `sort(metric)`)
	initialExpr, err := parser.ParseExpr("sort(metric)")
	require.NoError(t, err)

	labelTmpls := map[string]*ruletemplate.Expander{
		"dc": newTestExpander(t, "templated_rule/dc", `{{ fail "label boom" }}`),
	}
	lset := labels.FromStrings("dc", `{{ fail "label boom" }}`)

	rule := NewTemplatedRecordingRule("templated_rule", initialExpr, exprTmpl, lset, labelTmpls)

	_, err = rule.Eval(context.Background(), 0, ruleEvaluationTime, EngineQueryFunc(ng, storage), nil, 0)
	require.Error(t, err)
	require.ErrorContains(t, err, "label boom")
}

// TestTemplatedRecordingRuleEvalEmptyLabelDropped checks that a templated
// label whose rendered value is the empty string is dropped from the
// resulting series, matching labels.Builder.Set's treatment of an empty
// value as a deletion.
func TestTemplatedRecordingRuleEvalEmptyLabelDropped(t *testing.T) {
	storage := setUpRuleEvalTest(t)
	t.Cleanup(func() { storage.Close() })

	ng := testEngine(t)

	t.Setenv("PP_TEST_DC", "fra1")
	// Deliberately left unset so its rendered label value is empty.
	t.Setenv("PP_TEST_UNSET", "")

	exprTmpl := newTestExpander(t, "templated_rule", `sort(metric)`)
	initialExpr, err := parser.ParseExpr("sort(metric)")
	require.NoError(t, err)

	labelTmpls := map[string]*ruletemplate.Expander{
		"dc":     newTestExpander(t, "templated_rule/dc", `{{ env "PP_TEST_DC" }}`),
		"absent": newTestExpander(t, "templated_rule/absent", `{{ env "PP_TEST_UNSET" }}`),
	}
	lset := labels.FromStrings(
		"dc", `{{ env "PP_TEST_DC" }}`,
		"absent", `{{ env "PP_TEST_UNSET" }}`,
	)

	rule := NewTemplatedRecordingRule("templated_rule", initialExpr, exprTmpl, lset, labelTmpls)

	result, err := rule.Eval(context.Background(), 0, ruleEvaluationTime, EngineQueryFunc(ng, storage), nil, 0)
	require.NoError(t, err)

	for _, s := range result {
		require.True(t, s.Metric.Has("dc"), "expected 'dc' label to be present")
		require.False(t, s.Metric.Has("absent"), "expected 'absent' label to be dropped when its rendered value is empty")
	}
}

// TestTemplatedRecordingRuleString checks that String marshals the raw,
// unrendered template text (not the most recently rendered expression),
// together with 'template: true'.
func TestTemplatedRecordingRuleString(t *testing.T) {
	exprTmpl := newTestExpander(t, "templated_rule", `sort(metric) * {{ env "PP_TEST_SCALE" }}`)
	initialExpr, err := parser.ParseExpr("sort(metric) * 1")
	require.NoError(t, err)

	rule := NewTemplatedRecordingRule("templated_rule", initialExpr, exprTmpl, labels.EmptyLabels(), nil)

	require.Contains(t, rule.String(), `expr: sort(metric) * {{ env "PP_TEST_SCALE" }}`)
	require.Contains(t, rule.String(), "template: true")
}

func TestRecordingRule_SetNoDependencyRules(t *testing.T) {
	rule := NewRecordingRule("1", &parser.NumberLiteral{Val: 1}, labels.EmptyLabels())
	require.False(t, rule.NoDependencyRules())

	rule.SetNoDependencyRules(false)
	require.False(t, rule.NoDependencyRules())

	rule.SetNoDependencyRules(true)
	require.True(t, rule.NoDependencyRules())
}
