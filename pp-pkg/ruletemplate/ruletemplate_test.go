// Copyright OpCore

package ruletemplate

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestNewAndRender(t *testing.T) {
	t.Setenv("RULETEMPLATE_TEST_VAR", "hello")

	e, err := New("test", `{{ env "RULETEMPLATE_TEST_VAR" | upper }}`, 0, nil)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	got, err := e.Render(context.Background())
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}
	if want := "HELLO"; got != want {
		t.Errorf("Render() = %q, want %q", got, want)
	}

	if e.Raw() != `{{ env "RULETEMPLATE_TEST_VAR" | upper }}` {
		t.Errorf("Raw() = %q, want original template text", e.Raw())
	}
}

func TestNewSyntaxError(t *testing.T) {
	_, err := New("bad", `{{ .Unclosed`, 0, nil)
	if err == nil {
		t.Fatal("New() error = nil, want error for unclosed action")
	}
}

func TestRenderTimeout(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })

	funcs := map[string]any{
		"slow": func() (string, error) {
			<-release
			return "too late", nil
		},
	}

	e, err := newExpander("slow", `{{ slow }}`, 20*time.Millisecond, nil, funcs)
	if err != nil {
		t.Fatalf("newExpander() error = %v", err)
	}

	start := time.Now()
	_, err = e.Render(context.Background())
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("Render() error = nil, want timeout error")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Render() error = %v, want context.DeadlineExceeded", err)
	}
	if elapsed > time.Second {
		t.Errorf("Render() took %s, want it to return promptly on timeout", elapsed)
	}
}

func TestRenderContextCancellation(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })

	funcs := map[string]any{
		"slow": func() (string, error) {
			<-release
			return "too late", nil
		},
	}

	e, err := newExpander("slow", `{{ slow }}`, time.Minute, nil, funcs)
	if err != nil {
		t.Fatalf("newExpander() error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	start := time.Now()
	_, err = e.Render(ctx)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("Render() error = nil, want cancellation error")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Render() error = %v, want context.Canceled", err)
	}
	if elapsed > time.Second {
		t.Errorf("Render() took %s, want it to return promptly on cancellation", elapsed)
	}
}

func TestNewDefaultTimeout(t *testing.T) {
	e, err := New("test", `ok`, 0, nil)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if e.timeout != DefaultTimeout {
		t.Errorf("timeout = %s, want DefaultTimeout (%s)", e.timeout, DefaultTimeout)
	}
}

func TestFormat(t *testing.T) {
	tests := []struct {
		name string
		obj  interface{}
		args []interface{}
		want string
	}{
		{"plain string", "hello", nil, "hello"},
		{"error", errors.New("boom"), nil, "boom"},
		{"format string with args", "count=%d", []interface{}{3}, "count=3"},
		{"other type", 42, nil, "42"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := format(tt.obj, tt.args...); got != tt.want {
				t.Errorf("format() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNewCommonLoggerNil(t *testing.T) {
	if l := newCommonLogger(nil); l != nil {
		t.Errorf("newCommonLogger(nil) = %v, want nil", l)
	}
}

func TestNewCommonLoggerLogsViaTemplateFunc(t *testing.T) {
	var buf strings.Builder
	logger := testLogger{&buf}

	e, err := New("log", `{{ logInfo "hi %s" "there" }}`, 0, logger)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	if _, err := e.Render(context.Background()); err != nil {
		t.Fatalf("Render() error = %v", err)
	}

	if !strings.Contains(buf.String(), "hi there") {
		t.Errorf("log output = %q, want it to contain %q", buf.String(), "hi there")
	}
}
