package proctree

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/testask"
	"github.com/looptender/looptender/internal/testkill"
)

const roleVariable = "PROCTREE_ROLE"

func init() {
	switch os.Getenv(roleVariable) {
	case "last":
		time.Sleep(time.Minute)
		os.Exit(0)
	case "leaves", "stays":
		child := role("last")
		if err := child.Start(); err != nil {
			os.Exit(3)
		}
		fmt.Println(child.Process.Pid)
		if os.Getenv(roleVariable) == "stays" {
			time.Sleep(time.Minute)
		}
		os.Exit(0)
	case "owner":
		cmd := role("stays")
		cmd.Stdout = os.Stdout
		if _, err := Start(cmd); err != nil {
			os.Exit(3)
		}
		time.Sleep(time.Minute)
		os.Exit(0)
	}
}

func role(name string) *exec.Cmd { return roleIn(context.Background(), name) }

func roleIn(ctx context.Context, name string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, os.Args[0])
	cmd.Env = append(os.Environ(), roleVariable+"="+name)
	return cmd
}

func watchChild(t *testing.T, out *bufio.Reader) func() bool {
	t.Helper()
	line, err := out.ReadString('\n')
	pid, bad := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || bad != nil {
		t.Fatalf("no child: %q %v", line, err)
	}
	return testask.Watch(t, pid)
}

func TestWhatAProgramStartedEndsWithIt(t *testing.T) {
	for _, name := range []string{"leaves", "stays"} {
		for range 10 {
			ctx, cancel := context.WithCancel(context.Background())
			cmd := roleIn(ctx, name)
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			tree, err := Start(cmd)
			if err != nil {
				t.Fatal(err)
			}
			ended := watchChild(t, bufio.NewReader(out))
			if name == "stays" {
				cancel()
			}
			_ = cmd.Wait()
			tree.Close()
			cancel()
			if !ended() {
				t.Fatalf("a program that %s left its child running", name)
			}
		}
	}
}

func TestAProgramEndsWhenItsOwnerIsKilled(t *testing.T) {
	owner := role("owner")
	out, err := owner.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.Start(); err != nil {
		t.Fatal(err)
	}
	ended := watchChild(t, bufio.NewReader(out))
	if err := testkill.Process(owner.Process); err != nil {
		t.Fatal(err)
	}
	_ = owner.Wait()
	if !ended() {
		t.Fatal("the program outlived the process that started it")
	}
}

func TestAProgramThatDoesNotStartLeavesNothing(t *testing.T) {
	cmd := exec.Command(os.Args[0] + ".missing.exe")
	if tree, err := Start(cmd); err == nil || tree != nil || cmd.Process != nil {
		t.Fatalf("%v %v", tree, err)
	}
}
