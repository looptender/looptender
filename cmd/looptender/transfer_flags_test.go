package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

// A flag of another transfer subcommand is named, with where it applies,
// and a value is never echoed.
func TestTransferFlagErrorsNameTheFlag(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"preview", "--from", "thr_source", "--thread", "thr_destination"}, "transfer preview: --from applies only to transfer apply; see transfer preview --help"},
		{[]string{"preview", "--take-over", "--thread", "thr_destination"}, "transfer preview: --take-over applies only to transfer apply and recover"},
		{[]string{"preview", "--sideways"}, "transfer preview: unknown flag --sideways"},
		{[]string{"preview", "--timeout", "soon -x"}, "transfer preview: invalid value or missing argument for --timeout"},
		{[]string{"preview", "--thread"}, "transfer preview: invalid value or missing argument for --thread"},
		{[]string{"apply", "--offline"}, "transfer apply: --offline applies only to transfer preview; see transfer apply --help"},
	} {
		var out, errs bytes.Buffer
		code := transferCommand(env{ctx: context.Background(), stdout: &out, stderr: &errs}, tc.args, nil)
		if code != exitUsage || !strings.Contains(errs.String(), tc.want) || strings.Contains(errs.String(), "soon") {
			t.Errorf("%v: %d %q", tc.args, code, errs.String())
		}
	}
}
