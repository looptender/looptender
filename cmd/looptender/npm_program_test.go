package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/looptender/looptender/internal/testnpm"
)

func TestAccountAndDoctorChecksReachAnNpmProgram(t *testing.T) {
	args := []string{"--setting-sources", "", "--settings", `{"disableAllHooks":true}`, "auth", "status", "--json"}
	for name, run := range map[string]func(string, string) ([]byte, error){
		"account": func(cli, dir string) ([]byte, error) {
			return accountExec(context.Background(), cli, args, os.Environ(), dir)
		},
		"doctor": func(cli, dir string) ([]byte, error) {
			return doctorExec(context.Background(), cli, args, nil, dir)
		},
	} {
		for _, folder := range []string{"plain", "Example Person", "a,b"} {
			t.Run(name+" in "+folder, func(t *testing.T) {
				root := t.TempDir()
				program := testnpm.Install(t, filepath.Join(root, folder, "npm"), "claude", "{}", false)
				out, err := run(program.Path, root)
				calls := program.Calls(t)
				if err != nil || string(out) != "{}" || len(calls) != 1 || !reflect.DeepEqual(calls[0].Args, args) {
					t.Errorf("err %v, output %q, calls %q, want %q", err, out, calls, args)
				}
			})
		}
	}
}
