package servicebudget

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

var linuxClockChild = flag.Bool("servicebudget-native-clock-child", false, "owned Linux clock test child only")

type linuxClockIdentity struct {
	tid, tgid         string
	current, children namespaceID
}

// Caller stays on one OS thread; anchors remain open until checked release.
func linuxClockSnapshot() (id linuxClockIdentity, release func() error, err error) {
	release = func() error { return nil }
	link, e := os.Readlink("/proc/thread-self")
	if e != nil {
		return id, release, errors.New("thread-self unavailable")
	}
	path, e := offsetsPath(link)
	if e != nil {
		return id, release, errors.New("thread-self shape unavailable")
	}
	parts := strings.Split(link, "/")
	id.tgid, id.tid = parts[0], parts[2]
	if path != "/proc/"+id.tid+"/timens_offsets" {
		return id, release, errors.New("offset path does not name sampling TID")
	}
	status, e := boundedProc("/proc/thread-self/status", 65536)
	if e != nil {
		return id, release, errors.New("sampling-task status unavailable")
	}
	fields := map[string][]string{}
	for _, line := range strings.Split(status, "\n") {
		f := strings.Fields(line)
		if len(f) > 0 && (f[0] == "Pid:" || f[0] == "Tgid:" || f[0] == "NSpid:") {
			if _, seen := fields[f[0]]; seen {
				return id, release, errors.New("duplicate task identity field")
			}
			fields[f[0]] = f[1:]
		}
	}
	pid, tgid, nspid := fields["Pid:"], fields["Tgid:"], fields["NSpid:"]
	if len(pid) != 1 || len(tgid) != 1 || len(nspid) == 0 || pid[0] != id.tid || tgid[0] != id.tgid || nspid[0] != id.tid || nspid[len(nspid)-1] != strconv.Itoa(unix.Gettid()) {
		return id, release, errors.New("sampling-task PID namespace correspondence unavailable")
	}
	for _, v := range nspid {
		n, e := strconv.ParseUint(v, 10, 32)
		if e != nil || n == 0 || strconv.FormatUint(n, 10) != v {
			return id, release, errors.New("invalid sampling-task identity")
		}
	}
	pair, e := openNamespacePair()
	if e != nil {
		return id, release, errors.New("sampling-task namespace handles unavailable")
	}
	release = pair.close
	defer func() {
		if err != nil {
			if release() != nil {
				err = errors.New("namespace cleanup unavailable")
			}
			release = func() error { return nil }
		}
	}()
	if !coherent(pair) {
		return id, release, errors.New("current and children time namespaces differ")
	}
	id.current, id.children = pair.current, pair.children
	// Independently open the top-level mount-coordinate TID paths and compare
	// kernel descriptor identities with the production thread-self handles.
	for _, v := range []struct {
		name string
		want namespaceID
	}{{"time", pair.current}, {"time_for_children", pair.children}} {
		f, e := os.Open("/proc/" + id.tid + "/ns/" + v.name)
		if e != nil {
			return id, release, errors.New("top-level TID namespace unavailable")
		}
		var st unix.Stat_t
		se := unix.Fstat(int(f.Fd()), &st)
		ce := f.Close()
		if se != nil || ce != nil || v.want != (namespaceID{uint64(st.Dev), uint64(st.Ino)}) {
			return id, release, errors.New("namespace descriptor correspondence unavailable")
		}
	}
	offsets, e := boundedProc(path, 256)
	if e != nil || zeroOffsets(offsets) != nil {
		return id, release, errors.New("sampling-task zero offsets unavailable")
	}
	return id, release, nil
}
func linuxNativeTicks() (int64, error) {
	var ts unix.Timespec
	if e := unix.ClockGettime(unix.CLOCK_BOOTTIME, &ts); e != nil {
		return 0, e
	}
	return nanos(ts.Sec, ts.Nsec)
}

// Only prerequisite acquisition may be unavailable outside CI. Once admitted,
// real ReadClock/identity/bounds/cleanup failure is a test failure everywhere.
func linuxRequireClock(t *testing.T) {
	t.Helper()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	_, close, e := linuxClockSnapshot()
	if ce := close(); ce != nil {
		t.Fatal("native prerequisite cleanup failed")
	}
	if e != nil {
		if os.Getenv("LOOPTENDER_TEST_LINUX_CLOCK_REQUIRED") == "1" || os.Getenv("GITHUB_ACTIONS") == "true" || os.Getenv("CI") == "true" {
			t.Fatalf("required Linux qualification UNAVAILABLE: %v", e)
		}
		t.Skipf("Linux qualification UNAVAILABLE, not qualified: %v", e)
	}
}

func linuxPinnedSample() (s Sample, nonLeader bool, err error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	before, closeBefore, e := linuxClockSnapshot()
	if e != nil {
		return Sample{}, false, e
	}
	defer func() {
		if closeBefore() != nil {
			s = Sample{}
			err = errors.New("anchor cleanup failed")
		}
	}()
	nativeBefore, e := linuxNativeTicks()
	if e != nil {
		return Sample{}, false, e
	}
	s, e = ReadClock()
	if e != nil || !s.Known || s.NS <= 0 {
		return Sample{}, false, errors.New("production native clock unavailable")
	}
	nativeAfter, e := linuxNativeTicks()
	if e != nil || nativeBefore > s.NS || s.NS > nativeAfter {
		return Sample{}, false, errors.New("production sample outside native BOOTTIME brackets")
	}
	after, closeAfter, e := linuxClockSnapshot()
	if e != nil {
		return Sample{}, false, e
	}
	defer func() {
		if closeAfter() != nil {
			s = Sample{}
			err = errors.New("post-sample cleanup failed")
		}
	}()
	if before != after {
		return Sample{}, false, errors.New("sampling-task or namespace identity changed")
	}
	bootID, e := boot()
	if e != nil {
		return Sample{}, false, e
	}
	canonical, e := domain(bootID)
	if e != nil {
		return Sample{}, false, e
	}
	expected := sha256.Sum256([]byte("linux-boottime-bootid-thread-zero-timens-v2\x00" + canonical))
	if s.Domain != hex.EncodeToString(expected[:]) {
		return Sample{}, false, errors.New("native boot-domain binding mismatch")
	}
	return s, unix.Gettid() != os.Getpid(), nil
}
func TestLinuxNativeClockSamplingTask(t *testing.T) {
	linuxRequireClock(t)
	if _, _, e := linuxPinnedSample(); e != nil {
		t.Fatal(e)
	}
	t.Log("QUALIFIED native sampling-task/TID, namespace descriptor correspondence, zero offsets, boot binding and BOOTTIME sample brackets")
}

type linuxClockReceipt struct {
	PID       int    `json:"pid"`
	Sample    Sample `json:"sample"`
	NonLeader bool   `json:"nonLeader"`
}

// A child can pin a leader while one worker samples another thread. The parent
// owns the whole process, bounding this worker without a parent-side IO worker.
func linuxChildSample() (linuxClockReceipt, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if unix.Gettid() != os.Getpid() {
		s, n, e := linuxPinnedSample()
		return linuxClockReceipt{os.Getpid(), s, n}, e
	}
	type result struct {
		r linuxClockReceipt
		e error
	}
	done := make(chan result, 1)
	go func() { s, n, e := linuxPinnedSample(); done <- result{linuxClockReceipt{os.Getpid(), s, n}, e} }()
	r := <-done
	return r.r, r.e
}

type linuxClockOutput struct {
	b        bytes.Buffer
	overflow bool
}

func (o *linuxClockOutput) Write(b []byte) (int, error) {
	n := len(b)
	left := 4096 - o.b.Len()
	if len(b) > left {
		o.overflow = true
		b = b[:left]
	}
	_, _ = o.b.Write(b)
	return n, nil
}
func TestLinuxNativeClockCrossProcess(t *testing.T) {
	if *linuxClockChild {
		r, e := linuxChildSample()
		if e != nil || !r.NonLeader {
			t.Fatal("native non-leader child sample unavailable", e)
		}
		b, e := json.Marshal(r)
		if e != nil {
			t.Fatal(e)
		}
		fmt.Printf("CLOCK-RECEIPT %s\n", b)
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	linuxRequireClock(t)
	exe, e := os.Executable()
	if e != nil {
		t.Fatal("test executable unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	for i := 0; i < 3; i++ {
		start, e := linuxNativeTicks()
		if e != nil {
			t.Fatal("native before bracket failed")
		}
		parent, e := ReadClock()
		if e != nil || !parent.Known {
			t.Fatal("parent clock unavailable")
		}
		childCtx, stop := context.WithTimeout(ctx, 10*time.Second)
		cmd := exec.CommandContext(childCtx, exe, "-test.run=^TestLinuxNativeClockCrossProcess$", "-servicebudget-native-clock-child", "-test.timeout=8s")
		// No credentials/account/provider environment is needed or copied.
		cmd.Env = []string{"LOOPTENDER_TEST_LINUX_CLOCK_REQUIRED=1", "GOMAXPROCS=2"}
		var stdout, stderr linuxClockOutput
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		cmd.WaitDelay = time.Second
		runErr := cmd.Run()
		expired := childCtx.Err() != nil
		stop()
		end, e := linuxNativeTicks()
		if e != nil {
			t.Fatal("native after bracket failed")
		}
		if runErr != nil || expired || stdout.overflow || stderr.overflow {
			// Keep diagnostic failure text, without exposing receipt PID/domain.
			var diagnostics []string
			for _, line := range strings.Split(stdout.b.String(), "\n") {
				if !strings.HasPrefix(line, "CLOCK-RECEIPT ") {
					diagnostics = append(diagnostics, line)
				}
			}
			t.Fatalf("owned native child failed or unavailable: sample=%d timeout=%t outputOverflow=%t stdout=%q stderr=%q", i, expired, stdout.overflow || stderr.overflow, strings.Join(diagnostics, "\n"), stderr.b.String())
		}
		var receipt linuxClockReceipt
		receipts := 0
		for _, line := range strings.Split(stdout.b.String(), "\n") {
			if strings.HasPrefix(line, "CLOCK-RECEIPT ") {
				receipts++
				d := json.NewDecoder(strings.NewReader(strings.TrimPrefix(line, "CLOCK-RECEIPT ")))
				d.DisallowUnknownFields()
				if d.Decode(&receipt) != nil || d.Decode(new(any)) != io.EOF {
					t.Fatal("invalid owned-child receipt")
				}
			}
		}
		if receipts != 1 || receipt.PID <= 0 || receipt.PID != cmd.Process.Pid || receipt.PID == os.Getpid() || !receipt.NonLeader || !receipt.Sample.Known || receipt.Sample.Domain != parent.Domain || receipt.Sample.NS < start || receipt.Sample.NS > end || parent.NS < start || parent.NS > end {
			t.Fatal("owned child failed cross-process domain/time/thread proof")
		}
	}
	t.Log("QUALIFIED three reaped separate processes, non-leader sampling threads, equal boot domains and native BOOTTIME brackets")
}
func TestLinuxNativeClockReadFailures(t *testing.T) {
	var ts unix.Timespec
	// Positive INT_MAX cannot name a table clock; negative IDs encode CPU clocks.
	nativeErr := unix.ClockGettime(1<<31-1, &ts)
	if !errors.Is(nativeErr, unix.EINVAL) {
		t.Fatal("invalid native clock did not return EINVAL")
	}
	s, e := sample(func() (string, error) { return fictional, nil }, func() (int64, int64, error) { return 111, 222, nativeErr }, scheme)
	if e == nil || s != (Sample{}) {
		t.Fatal("native invalid-clock error produced a usable sample")
	}
	t.Log("QUALIFIED native EINVAL refused, including nonzero partial clock values")
	dir := t.TempDir()
	for _, kind := range []string{"missing", "oversize", "denied"} {
		t.Run(kind, func(t *testing.T) {
			path := dir + "/fictional-" + kind + "-boot-id"
			if kind != "missing" {
				data := fictional
				if kind == "oversize" {
					data += strings.Repeat("x", 64)
				}
				if e := os.WriteFile(path, []byte(data), 0600); e != nil {
					t.Fatal("owned evidence fixture creation failed")
				}
			}
			if kind == "denied" {
				if e := os.Chmod(path, 0); e != nil {
					t.Fatal("owned evidence permission fixture failed")
				}
				t.Cleanup(func() {
					if os.Chmod(path, 0600) != nil {
						t.Error("owned fixture permission cleanup failed")
					}
				})
				f, openErr := os.Open(path)
				if openErr == nil {
					if f.Close() != nil {
						t.Fatal("privileged fixture cleanup failed")
					}
					t.Skip("UNAVAILABLE denied-read fixture: privileged access bypassed DAC; denied refusal NOT exercised")
				}
				if !errors.Is(openErr, os.ErrPermission) {
					t.Fatal("owned denied fixture did not return permission error")
				}
			}
			if kind == "missing" {
				f, openErr := os.Open(path)
				if f != nil {
					if f.Close() != nil {
						t.Fatal("unexpected missing fixture cleanup failed")
					}
					t.Fatal("missing fixture unexpectedly opened")
				}
				if !errors.Is(openErr, os.ErrNotExist) {
					t.Fatal("owned missing fixture did not return ENOENT")
				}
			}
			value, readErr := boundedProc(path, 37)
			if readErr == nil || value != "" {
				t.Fatal("native missing/denied/oversize read yielded usable bytes")
			}
			s, e := sample(func() (string, error) { return value, readErr }, elapsed, scheme)
			if e == nil || s != (Sample{}) {
				t.Fatal("native evidence-read error produced a sample")
			}
			t.Log("QUALIFIED owned native evidence read refused; fixed procfs path was not mutated")
		})
	}
}
