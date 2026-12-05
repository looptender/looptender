package sharedpaths

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func guardianFixture() guardianDescriptor {
	return guardianDescriptor{Version: 1, Nonce: strings.Repeat("a", 64), BudgetMS: 2000, Operation: "version", Scratch: "/fiction/scratch"}
}
func TestGuardianDescriptor(t *testing.T) {
	badUTF := guardianFixture()
	badUTF.Scratch = "/fiction/\xff"
	if _, e := marshalGuardianDescriptor(badUTF); e == nil {
		t.Fatal("marshal replaced invalid UTF8")
	}
	for _, op := range []string{"version", "config", "cat-file", "ancestor", "tree", "diff"} {
		d := guardianFixture()
		d.Operation = op
		if op == "config" {
			d.Config = d.Scratch + "/config-31"
		} else if op != "version" {
			d.Repository = &guardianRepository{"/fiction/admin", "/fiction/work"}
			d.Index = d.Scratch + "/index-0"
			d.Base = strings.Repeat("b", 40)
			if op == "ancestor" {
				d.Head = strings.Repeat("c", 40)
			}
		}
		raw, e := marshalGuardianDescriptor(d)
		if e != nil {
			t.Fatal(op, e)
		}
		got, e := parseGuardianDescriptor(raw)
		if e != nil || !reflect.DeepEqual(got, d) {
			t.Fatal(op, "roundtrip")
		}
	}
	raw, _ := marshalGuardianDescriptor(guardianFixture())
	for name, mutate := range map[string]func(map[string]any){
		"unknown": func(m map[string]any) { m["argv"] = []string{"--help"} }, "missing": func(m map[string]any) { delete(m, "repository") }, "null": func(m map[string]any) { m["index"] = nil }, "version": func(m map[string]any) { m["version"] = 2 }, "budget-zero": func(m map[string]any) { m["budgetMs"] = 0 }, "budget-over": func(m map[string]any) { m["budgetMs"] = 5001 }, "relative": func(m map[string]any) { m["scratch"] = "fiction" }, "unclean": func(m map[string]any) { m["scratch"] = "/fiction/../scratch" }, "nul": func(m map[string]any) { m["scratch"] = "/fiction\x00" }, "path-limit": func(m map[string]any) { m["scratch"] = "/" + strings.Repeat("x", 4096) }, "nonce": func(m map[string]any) { m["nonce"] = strings.Repeat("A", 64) }, "operation": func(m map[string]any) { m["operation"] = "exec" }, "wrong-shape": func(m map[string]any) { m["base"] = strings.Repeat("b", 40) }, "wrong-repo": func(m map[string]any) { m["repository"] = map[string]string{"admin": "/a", "work": "/w"} },
	} {
		t.Run(name, func(t *testing.T) {
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			mutate(m)
			b, _ := json.Marshal(m)
			d, e := parseGuardianDescriptor(b)
			if e == nil || !reflect.DeepEqual(d, guardianDescriptor{}) {
				t.Fatal("invalid descriptor admitted")
			}
		})
	}
	for _, b := range [][]byte{
		append(append([]byte{}, raw...), []byte(" {}")...), bytes.Replace(raw, []byte(`"version":1`), []byte(`"version":1,"\u0076ersion":1`), 1), bytes.Replace(raw, []byte(`"version":1`), []byte(`"Version":1`), 1), bytes.Replace(raw, []byte(`"budgetMs":2000`), []byte(`"budgetMs":2e3`), 1), bytes.Replace(raw, []byte(`"scratch":"/fiction/scratch"`), []byte(`"scratch":"/\ud800"`), 1), append([]byte{0xff}, raw...), append(bytes.Repeat([]byte(" "), guardianDescriptorLimit), raw...),
	} {
		if _, e := parseGuardianDescriptor(b); e == nil {
			t.Fatal("lexical refusal missing")
		}
	}
	for _, n := range []string{"00", "32", "-1", "1/x"} {
		d := guardianFixture()
		d.Operation = "config"
		d.Config = d.Scratch + "/config-" + n
		if _, e := marshalGuardianDescriptor(d); e == nil {
			t.Fatal("slot", n)
		}
	}
	// Whitespace is legal inside the bounded descriptor, but exact bytes bind it.
	padded := append(bytes.Repeat([]byte(" "), guardianDescriptorLimit-len(raw)), raw...)
	if _, e := parseGuardianDescriptor(padded); e != nil {
		t.Fatal("equality", e)
	}
	b1, _ := guardianDescriptorBinding(raw)
	b2, _ := guardianDescriptorBinding(padded)
	if b1.Digest == b2.Digest || b1.Nonce != b2.Nonce {
		t.Fatal("exact byte binding")
	}
}
func TestGuardianStatus(t *testing.T) {
	raw, _ := marshalGuardianDescriptor(guardianFixture())
	b, _ := guardianDescriptorBinding(raw)
	ready, _ := encodeGuardianStatus(guardianStatus{Type: 1}, b)
	if string(ready[:4]) != "FCG1" || ready[4] != 1 || !bytes.Equal(ready[12:44], b.Nonce[:]) || !bytes.Equal(ready[44:], b.Digest[:]) {
		t.Fatal("layout")
	}
	for _, s := range []guardianStatus{{2, 1, 0}, {2, 1, 255}, {2, 2, 1}, {2, 2, 31}, {2, 3, 0}, {2, 4, 0}} {
		end, e := encodeGuardianStatus(s, b)
		if e != nil {
			t.Fatal(e)
		}
		all := append(append([]byte{}, ready[:]...), end[:]...)
		var r guardianStatusReader
		var got []guardianStatus
		for _, v := range all {
			rows, e := r.Feed([]byte{v}, b)
			if e != nil {
				t.Fatal(e)
			}
			got = append(got, rows...)
		}
		if !r.Complete() || len(got) != 2 || got[1] != s {
			t.Fatal("stream")
		}
		if _, e = r.Feed([]byte{0}, b); e == nil || r.Complete() {
			t.Fatal("extra byte admitted")
		}
	}
	for _, s := range []guardianStatus{{0, 0, 0}, {1, 1, 0}, {1, 0, 1}, {2, 0, 0}, {2, 1, 256}, {2, 2, 0}, {2, 2, 32}, {2, 3, 1}, {2, 4, 1}, {3, 1, 0}} {
		if _, e := encodeGuardianStatus(s, b); e == nil {
			t.Fatal("invalid status")
		}
	}
	end, _ := encodeGuardianStatus(guardianStatus{2, 1, 0}, b)
	cases := [][]byte{end[:], append(append([]byte{}, ready[:]...), ready[:]...), append(append(append([]byte{}, ready[:]...), end[:]...), 0)}
	for _, offset := range []int{0, 6, 7, 12, 44} {
		bad := ready
		bad[offset] ^= 1
		cases = append(cases, bad[:])
	}
	bad := end
	binary.BigEndian.PutUint32(bad[8:12], 256)
	cases = append(cases, append(append([]byte{}, ready[:]...), bad[:]...))
	for _, data := range cases {
		var r guardianStatusReader
		if _, e := r.Feed(data, b); e == nil || r.Complete() {
			t.Fatal("invalid stream admitted")
		}
		if _, e := r.Feed(nil, b); e == nil {
			t.Fatal("refusal not latched")
		}
	}
	var r guardianStatusReader
	_, _ = r.Feed(ready[:], b)
	if r.Complete() {
		t.Fatal("missing terminal complete")
	}
	b.Nonce[0] ^= 1
	if _, e := r.Feed(end[:], b); e == nil {
		t.Fatal("binding switch")
	}
}
