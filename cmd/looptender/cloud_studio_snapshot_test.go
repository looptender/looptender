package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/cloud"
)

type snapshotMarkers struct {
	n       int
	texts   map[string]string
	dates   map[string]string
	numbers map[string]string
	bools   []markedBool
}

type markedBool struct {
	v    reflect.Value
	path string
}

var (
	markerText    = regexp.MustCompile(`mark\d{5}q`)
	markerDate    = regexp.MustCompile(`20[0-2]\d-\d\d-\d\d`)
	markerNumber  = regexp.MustCompile(`\b7\d{4}\b`)
	markerDayZero = time.Date(2001, 1, 1, 12, 0, 0, 0, time.UTC)
	rawMessage    = reflect.TypeFor[json.RawMessage]()
	timeType      = reflect.TypeFor[time.Time]()
)

func (m *snapshotMarkers) fill(v reflect.Value, path string) {
	switch {
	case v.Type() == timeType:
		m.n++
		at := markerDayZero.AddDate(0, 0, m.n)
		m.dates[at.Format("2006-01-02")] = path
		v.Set(reflect.ValueOf(at))
		return
	case v.Type() == rawMessage:
		return
	}
	switch v.Kind() {
	case reflect.Bool:
		m.bools = append(m.bools, markedBool{v, path})
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if v.Type().Bits() >= 32 {
			v.SetInt(int64(m.number(path)))
		}
	case reflect.Uint, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if v.Type().Bits() >= 32 {
			v.SetUint(uint64(m.number(path)))
		}
	case reflect.Float32, reflect.Float64:
		v.SetFloat(float64(m.number(path)))
	case reflect.String:
		m.n++
		marker := fmt.Sprintf("mark%05dq", m.n)
		m.texts[marker] = path
		v.SetString(marker)
	case reflect.Pointer:
		if v.IsNil() {
			v.Set(reflect.New(v.Type().Elem()))
		}
		m.fill(v.Elem(), path)
	case reflect.Struct:
		for i := range v.NumField() {
			f := v.Type().Field(i)
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if !f.IsExported() || name == "-" {
				continue
			}
			if name == "" {
				name = f.Name
			}
			m.fill(v.Field(i), path+"."+name)
		}
	case reflect.Slice:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return
		}
		s := reflect.MakeSlice(v.Type(), 1, 1)
		m.fill(s.Index(0), path+"[]")
		v.Set(s)
	case reflect.Map:
		if v.Type().Key().Kind() != reflect.String {
			return
		}
		mp := reflect.MakeMap(v.Type())
		m.n++
		key := reflect.ValueOf(fmt.Sprintf("mark%05dq", m.n)).Convert(v.Type().Key())
		m.texts[key.String()] = path + "{key}"
		val := reflect.New(v.Type().Elem()).Elem()
		m.fill(val, path+"{}")
		mp.SetMapIndex(key, val)
		v.Set(mp)
	}
}

func (m *snapshotMarkers) number(path string) int {
	m.n++
	n := 70000 + m.n
	m.numbers[fmt.Sprint(n)] = path
	return n
}

func TestEveryStudioSnapshotFieldIsLeftOutOfTheCloudPayloadUnlessListed(t *testing.T) {
	var snap studioSnapshot
	m := &snapshotMarkers{texts: map[string]string{}, dates: map[string]string{}, numbers: map[string]string{}}
	m.fill(reflect.ValueOf(&snap).Elem(), "")
	snap.NeedsYou[0].Key = snap.Loops[0].Key
	snap.Loops[0].Archived, snap.Loops[0].Inactive, snap.Loops[0].State = false, false, "working"
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{".accounts.items[].login.text", ".accounts.items[].login.sameAs[]", ".accounts.items[].signInCheck.text", ".accounts.items[].label", ".accounts.items[].id"} {
		marker := ""
		for k, p := range m.texts {
			if p == field {
				marker = k
			}
		}
		if marker == "" || !bytes.Contains(raw, []byte(marker)) {
			t.Fatalf("the Studio snapshot does not carry %s, so this test would not see it leak", field)
		}
	}
	everywhere := []string{".build", ".readAt", ".summary.loops", ".summary.working", ".summary.needsYou", ".summary.atLimit", ".summary.inactive", ".summary.archived", ".summary.lanes"}
	listedLoop := []string{".loops[].checkedAt", ".needsYou[].since", ".loops[].sends.used", ".loops[].sends.max", ".loops[].lanes.items[].number"}
	namesOnly := []string{".loops[].name", ".loops[].lanes.items[].title", ".loops[].model"}
	levels := []struct {
		level   cloud.Masking
		allowed []string
	}{
		{cloud.MaskCounts, everywhere},
		{cloud.MaskOrdinal, append(slices.Clone(everywhere), listedLoop...)},
		{cloud.MaskNames, append(append(slices.Clone(everywhere), listedLoop...), namesOnly...)},
	}
	base := studioSnapshotPayloads(t, &snap)
	for i, x := range levels {
		body := base[i]
		var found []string
		for _, mk := range markerText.FindAllString(string(body), -1) {
			found = append(found, m.texts[mk])
		}
		for _, d := range markerDate.FindAllString(string(body), -1) {
			if p, ok := m.dates[d]; ok {
				found = append(found, p)
			}
		}
		for _, n := range markerNumber.FindAllString(string(body), -1) {
			if p, ok := m.numbers[n]; ok {
				found = append(found, p)
			}
		}
		for _, p := range found {
			if !slices.Contains(x.allowed, p) {
				t.Errorf("%s: the cloud payload carries the Studio snapshot's %s:\n%s", x.level, p, body)
			}
		}
		if x.level == cloud.MaskNames && !slices.Contains(found, ".loops[].name") {
			t.Errorf("names: the loop's name is not sent, so this test no longer sees what is sent:\n%s", body)
		}
		if x.level != cloud.MaskNames && slices.Contains(found, ".loops[].name") {
			t.Errorf("%s: the loop's name is sent", x.level)
		}
	}
	boolsThatShape := map[string][]cloud.Masking{}
	for _, b := range m.bools {
		b.v.SetBool(true)
		flipped := studioSnapshotPayloads(t, &snap)
		b.v.SetBool(false)
		for i, x := range levels {
			if !bytes.Equal(flipped[i], base[i]) {
				boolsThatShape[b.path] = append(boolsThatShape[b.path], x.level)
			}
		}
	}
	if len(m.bools) == 0 {
		t.Fatal("no true-or-false field was found, so this test would not see one leak")
	}
	shaping := map[string][]cloud.Masking{
		".complete":         {cloud.MaskCounts, cloud.MaskOrdinal, cloud.MaskNames},
		".loops[].archived": {cloud.MaskOrdinal, cloud.MaskNames},
		".loops[].inactive": {cloud.MaskOrdinal, cloud.MaskNames},
		".loops[].needsYou": {cloud.MaskOrdinal, cloud.MaskNames},
	}
	for path, at := range boolsThatShape {
		if !slices.Equal(at, shaping[path]) {
			t.Errorf("turning on the Studio snapshot's %s changes the cloud payload at %v; listed: %v", path, at, shaping[path])
		}
	}
	for path := range shaping {
		if _, ok := boolsThatShape[path]; !ok {
			t.Errorf("turning on the Studio snapshot's %s no longer changes the cloud payload, so this test no longer sees what is sent", path)
		}
	}
}

func studioSnapshotPayloads(t *testing.T, snap *studioSnapshot) [][]byte {
	t.Helper()
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := cloud.ParseSnapshot(raw)
	if err != nil {
		t.Fatal(err)
	}
	device := cloud.Device{ID: "0b5c7e1a-4f2d-4c3b-9a8e-1f2e3d4c5b6a", Name: "Fictional Laptop", OS: "darwin", LoopSecret: bytes.Repeat([]byte{7}, 32)}
	var bodies [][]byte
	for _, level := range []cloud.Masking{cloud.MaskCounts, cloud.MaskOrdinal, cloud.MaskNames} {
		p, err := cloud.Build(parsed, device, level, time.Date(2040, 6, 1, 0, 0, 0, 0, time.UTC))
		if err != nil {
			t.Fatal(err)
		}
		body, err := cloud.Encode(p)
		if err != nil {
			t.Fatal(err)
		}
		bodies = append(bodies, body)
	}
	return bodies
}
