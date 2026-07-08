// Copyright OpCore

// Package ruletemplate renders Go templates against environment variables
// and a curated set of template functions, for use in Prometheus recording
// rule expressions and label values.
//
// Templates are always rendered with a nil data object: the only inputs
// available to a template are environment variables (via the env function)
// and the template functions themselves, there is no $labels/$value style
// context. Rendering is subject to a timeout, after which the render call
// returns so that a single slow or hanging template function cannot stall
// rule evaluation indefinitely; the function call itself is not forcibly
// interrupted and may keep running in the background until it returns, see
// Expander.Render.
package ruletemplate

import (
	"context"
	"fmt"
	"time"

	"github.com/go-kit/log"

	"github.com/devopsext/tools/render/lite"
)

// DefaultTimeout is the render timeout used by New when it is called with a
// non-positive timeout.
const DefaultTimeout = 5 * time.Second

// Expander renders a single template's text, compiled once at construction
// time. Its zero value is not usable; construct one with New. Expander is
// safe for concurrent use by multiple goroutines.
type Expander struct {
	name    string
	raw     string
	timeout time.Duration
	tpl     *lite.TextTemplate
}

// New parses and compiles text as a Go template named name, wiring in the
// function map provided by github.com/devopsext/tools/render/lite (env,
// regex*, to/fromJson, to/fromYaml, sprig's base functions, and so on). It
// returns an error if text fails to parse, so that template syntax errors
// are caught at rule-load time rather than at evaluation time.
//
// name is used only for error context, for example the owning rule's name.
// timeout bounds every call to the returned Expander's Render method; a
// non-positive timeout is replaced with DefaultTimeout. logger, if non-nil,
// receives output from the template's log* functions (logError, logWarn,
// logDebug, logInfo).
func New(name, text string, timeout time.Duration, logger log.Logger) (*Expander, error) {
	return newExpander(name, text, timeout, logger, nil)
}

// newExpander is the shared implementation behind New. funcs, when non-nil,
// overrides or extends the default function map; it exists so package tests
// can install deliberately slow functions to exercise Render's timeout
// behaviour, without widening the public API surface of New.
func newExpander(name, text string, timeout time.Duration, logger log.Logger, funcs map[string]any) (*Expander, error) {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}

	tpl, err := lite.NewTextTemplate(lite.TemplateOptions{
		Name:       name,
		Content:    text,
		TimeFormat: time.RFC3339Nano,
		Funcs:      funcs,
	}, newCommonLogger(logger))
	if err != nil {
		return nil, fmt.Errorf("ruletemplate: parse %q: %w", name, err)
	}

	return &Expander{
		name:    name,
		raw:     text,
		timeout: timeout,
		tpl:     tpl,
	}, nil
}

// Render executes the template with a nil data object and returns the
// resulting text.
//
// Render enforces both e's configured timeout and ctx's cancellation: it
// runs the underlying render in a background goroutine and returns as soon
// as the render completes or ctx is done (which happens on cancellation or
// once the timeout elapses), whichever comes first. The underlying render,
// performed by github.com/devopsext/tools/render/lite, cannot be
// interrupted mid-flight: individual template functions such as httpGet
// enforce their own internal timeouts, but Render has no way to abort a
// render that is already in progress. So, on timeout or cancellation,
// Render returns an error immediately while the render keeps running in the
// background until it finishes on its own; its eventual result is sent on a
// buffered channel and discarded, so the goroutine never blocks on send and
// never leaks.
func (e *Expander) Render(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()

	type result struct {
		out []byte
		err error
	}

	done := make(chan result, 1)
	go func() {
		out, err := e.tpl.RenderObject(nil)
		done <- result{out: out, err: err}
	}()

	select {
	case r := <-done:
		if r.err != nil {
			return "", fmt.Errorf("ruletemplate: render %q: %w", e.name, r.err)
		}
		return string(r.out), nil
	case <-ctx.Done():
		return "", fmt.Errorf("ruletemplate: render %q: %w", e.name, ctx.Err())
	}
}

// Raw returns the original, uncompiled template text passed to New.
func (e *Expander) Raw() string {
	return e.raw
}
