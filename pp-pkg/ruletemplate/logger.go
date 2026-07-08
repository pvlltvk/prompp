// Copyright OpCore

package ruletemplate

import (
	"fmt"

	"github.com/go-kit/log"
	"github.com/go-kit/log/level"

	"github.com/devopsext/tools/common"
)

// commonLogger adapts a github.com/go-kit/log.Logger to the
// github.com/devopsext/tools/common.Logger interface expected by
// render/lite, so that a template's log* functions (logError, logWarn,
// logDebug, logInfo) route into Prometheus's own logging.
type commonLogger struct {
	logger log.Logger
}

// newCommonLogger returns a common.Logger backed by logger. render/lite's
// Template treats a nil common.Logger as a no-op logger, so newCommonLogger
// returns nil when logger is nil rather than wrapping it.
func newCommonLogger(logger log.Logger) common.Logger {
	if logger == nil {
		return nil
	}
	return &commonLogger{logger: logger}
}

// Info logs obj and args at info level.
func (l *commonLogger) Info(obj interface{}, args ...interface{}) {
	level.Info(l.logger).Log("msg", format(obj, args...))
}

// Warn logs obj and args at warn level.
func (l *commonLogger) Warn(obj interface{}, args ...interface{}) {
	level.Warn(l.logger).Log("msg", format(obj, args...))
}

// Debug logs obj and args at debug level.
func (l *commonLogger) Debug(obj interface{}, args ...interface{}) {
	level.Debug(l.logger).Log("msg", format(obj, args...))
}

// Error logs obj and args at error level.
func (l *commonLogger) Error(obj interface{}, args ...interface{}) {
	level.Error(l.logger).Log("msg", format(obj, args...))
}

// Panic logs obj and args at error level.
//
// render/lite never calls common.Logger.Panic (only Info, Warn, Debug, and
// Error back its log* template functions), so this implementation exists
// only for interface completeness. It deliberately does not panic: doing so
// would crash the goroutine evaluating a recording rule rather than the
// template render call that triggered it.
func (l *commonLogger) Panic(obj interface{}, args ...interface{}) {
	level.Error(l.logger).Log("msg", format(obj, args...))
}

// format turns obj and args into a single log message. obj may be an error,
// a printf-style format string, or any other value; args, when present, are
// applied to obj as fmt.Sprintf arguments, mirroring the convention used by
// github.com/devopsext/tools/common's own logger implementations.
func format(obj interface{}, args ...interface{}) string {
	var message string
	switch v := obj.(type) {
	case error:
		message = v.Error()
	case string:
		message = v
	default:
		message = fmt.Sprint(obj)
	}
	if len(args) > 0 {
		return fmt.Sprintf(message, args...)
	}
	return message
}
