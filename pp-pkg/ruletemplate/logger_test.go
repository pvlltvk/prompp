// Copyright OpCore

package ruletemplate

import (
	"fmt"
	"strings"
)

// testLogger is a minimal github.com/go-kit/log.Logger that appends
// formatted key/value pairs to an underlying strings.Builder, for
// asserting on log output in tests.
type testLogger struct {
	buf *strings.Builder
}

// Log implements github.com/go-kit/log.Logger.
func (l testLogger) Log(keyvals ...interface{}) error {
	fmt.Fprintln(l.buf, keyvals...)
	return nil
}
