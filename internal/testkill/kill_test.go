package testkill

import (
	"bufio"
	"io"
	"net"
	"os"
	"os/exec"
	"testing"
	"time"
)

const childEnv = "TESTKILL_CHILD"

func TestMain(m *testing.M) {
	switch os.Getenv(childEnv) {
	case "exit":
		os.Exit(1)
	case "wait":
		conn, err := net.Dial("tcp", os.Args[1])
		if err != nil {
			os.Exit(2)
		}
		conn.Write([]byte("ready\n"))
		time.Sleep(time.Minute)
		os.Exit(3)
	}
	os.Exit(m.Run())
}

func child(t *testing.T, action string, args ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), childEnv+"="+action)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return cmd
}

func TestAKilledProcessIsToldFromOneThatFailed(t *testing.T) {
	failed := child(t, "exit")
	failed.Wait()
	if code := failed.ProcessState.ExitCode(); code != 1 || code == Code {
		t.Fatalf("a process that failed ended with %d", code)
	}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	killed := child(t, "wait", l.Addr().String())
	conn, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetReadDeadline(time.Now().Add(20 * time.Second))
	r := bufio.NewReader(conn)
	if line, err := r.ReadString('\n'); line != "ready\n" {
		t.Fatalf("%q %v", line, err)
	}
	if err := Process(killed.Process); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReadByte(); !ConnectionEnded(err) {
		t.Fatalf("the connection of a killed process: %v", err)
	}
	killed.Wait()
	if code := killed.ProcessState.ExitCode(); code != Code {
		t.Fatalf("a killed process ended with %d, want %d", code, Code)
	}
}

func TestOnlyAnEndedConnectionCounts(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		want bool
	}{
		"end of file": {io.EOF, true},
		"a timeout":   {os.ErrDeadlineExceeded, false},
		"closed here": {net.ErrClosed, false},
		"no error":    {nil, false},
	} {
		if got := ConnectionEnded(c.err); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
