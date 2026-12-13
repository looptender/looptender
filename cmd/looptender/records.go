package main

import (
	"bufio"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/recordsign"
)

const recordsUsage = "usage: looptender records key create [--yes]\n" +
	"       looptender records key show [--json]\n" +
	"       looptender records key retire [--yes]\n" +
	"       looptender records signing -c CONFIG [on|off] [--json]"

const recordsNotPerson = "a person's step: it is accepted only from an ordinary terminal outside BB, with no BB thread identity and no loop supervisor marker in this process or any process that started it (a variable that is present counts, even empty); nothing written"

var recordsChain peerProcess = systemPeerProcess{}

var recordsByPerson = func() bool {
	return enrollByPerson() && !peerChainAgent(recordsChain, os.Getpid(), os.Getuid())
}

var recordsStore = recordsign.DefaultStore

var recordsAnswer io.Reader = os.Stdin

var recordsRandom io.Reader = rand.Reader

var recordsNow = time.Now

func recordsCommand(e env, args []string) int {
	switch {
	case len(args) >= 2 && args[0] == "key" && args[1] == "create":
		return recordsKeyCreate(e, args[2:])
	case len(args) >= 2 && args[0] == "key" && args[1] == "show":
		return recordsKeyShow(e, args[2:])
	case len(args) >= 2 && args[0] == "key" && args[1] == "retire":
		return recordsKeyRetire(e, args[2:])
	case len(args) >= 1 && args[0] == "signing":
		return recordsSigning(e, args[1:])
	}
	e.errf("%s", recordsUsage)
	return exitUsage
}

func recordsFlags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet("records "+name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

func recordsParse(e env, fs *flag.FlagSet, args []string) int {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(e.stdout)
			fs.PrintDefaults()
			return exitOK
		}
		e.errf("%s", recordsUsage)
		return exitUsage
	}
	if fs.NArg() != 0 {
		e.errf("%s", recordsUsage)
		return exitUsage
	}
	return -1
}

func recordsConfirm(e env, question string) bool {
	fmt.Fprintf(e.stdout, "%s [y/N] ", question)
	line, _ := bufio.NewReader(io.LimitReader(recordsAnswer, 64)).ReadString('\n')
	a := strings.ToLower(strings.TrimSpace(line))
	if a != "y" && a != "yes" {
		fmt.Fprintln(e.stdout, "\nnothing written")
		return false
	}
	return true
}

func recordsKeyCreate(e env, args []string) int {
	fs := recordsFlags("key create")
	yes := fs.Bool("yes", false, "skip the y/N question, for a script the person runs")
	if code := recordsParse(e, fs, args); code >= 0 {
		return code
	}
	if !recordsByPerson() {
		e.errf("records key create refused: creating the signing key is %s", recordsNotPerson)
		return exitFailed
	}
	s, err := recordsStore()
	if err != nil {
		e.errf("records key create refused: %v; nothing written", err)
		return exitFailed
	}
	if p, err := s.ReadPublic(); err == nil {
		e.errf("records key create refused: this device already has key %s; nothing written", p.Fingerprint())
		return exitFailed
	} else if !errors.Is(err, recordsign.ErrNoKey) {
		e.errf("records key create refused: %v; nothing written", err)
		return exitFailed
	}
	w := e.stdout
	fmt.Fprintln(w, "Lane-record signing key for this device")
	fmt.Fprintln(w, "  Kind        one Ed25519 key, made here from the system's random source; never imported, copied or derived")
	fmt.Fprintf(w, "  Kept in     %s\n", s.Where())
	fmt.Fprintln(w, "  Signs       only lane records Looptender writes, for loops where you turn signing on")
	fmt.Fprintln(w, "  Never       a commit, tag, release, or anything an agent supplies; never sent anywhere")
	fmt.Fprintln(w, "  A signature shows only that this key signed a statement naming a record's bytes;")
	fmt.Fprintln(w, "  not who wrote the code, whether the work is right, or when anything happened")
	if !*yes && !recordsConfirm(e, "Create the key?") {
		return exitFailed
	}
	p, err := s.Create(e.ctx, recordsNow(), recordsRandom)
	if err != nil {
		e.errf("records key create: %v", err)
		return exitFailed
	}
	fmt.Fprintf(w, "created key %s\npublic key %s\n", p.Fingerprint(), p.PublicKeyHex)
	return exitOK
}

func recordsKeyShow(e env, args []string) int {
	fs := recordsFlags("key show")
	asJSON := fs.Bool("json", false, "versioned JSON")
	if code := recordsParse(e, fs, args); code >= 0 {
		return code
	}
	s, err := recordsStore()
	if err != nil {
		e.errf("records key show: %v", err)
		return exitFailed
	}
	p, err := s.ReadPublic()
	if errors.Is(err, recordsign.ErrNoKey) {
		if *asJSON {
			return recordsJSON(e, map[string]any{"version": 1, "key": nil})
		}
		fmt.Fprintln(e.stdout, "no signing key on this device; lane records stay unsigned")
		return exitOK
	}
	if err != nil {
		e.errf("records key show: %v", err)
		return exitFailed
	}
	if *asJSON {
		return recordsJSON(e, map[string]any{"version": 1, "key": map[string]any{
			"key": p.Fingerprint(), "keySha256": p.KeySha256, "alg": p.Alg, "publicKeyHex": p.PublicKeyHex, "store": p.Store, "createdAt": p.CreatedAt}})
	}
	fmt.Fprintf(e.stdout, "key %s (ed25519), kept in the %s store, created %s\npublic key %s\nkey sha256 %s\n",
		p.Fingerprint(), p.Store, p.CreatedAt.UTC().Format(time.RFC3339), p.PublicKeyHex, p.KeySha256)
	return exitOK
}

func recordsKeyRetire(e env, args []string) int {
	fs := recordsFlags("key retire")
	yes := fs.Bool("yes", false, "skip the y/N question, for a script the person runs")
	if code := recordsParse(e, fs, args); code >= 0 {
		return code
	}
	if !recordsByPerson() {
		e.errf("records key retire refused: retiring the signing key is %s", recordsNotPerson)
		return exitFailed
	}
	s, err := recordsStore()
	if err != nil {
		e.errf("records key retire: %v", err)
		return exitFailed
	}
	p, err := s.ReadPublic()
	if err != nil {
		e.errf("records key retire: %v", err)
		return exitFailed
	}
	fmt.Fprintf(e.stdout, "Retire key %s: its secret is deleted and no record is signed with it again.\n", p.Fingerprint())
	fmt.Fprintln(e.stdout, "Bundles it already signed stay as they are and still check against its public key.")
	if !*yes && !recordsConfirm(e, "Retire the key?") {
		return exitFailed
	}
	if _, err := s.Retire(e.ctx); err != nil {
		e.errf("records key retire: %v", err)
		return exitFailed
	}
	fmt.Fprintf(e.stdout, "retired key %s\n", p.Fingerprint())
	return exitOK
}

func recordsJSON(e env, v any) int {
	if json.NewEncoder(e.stdout).Encode(v) != nil {
		return exitFailed
	}
	return exitOK
}

func recordsSigning(e env, args []string) int {
	fs := recordsFlags("signing")
	path := fs.String("c", "", configFlagHelp("configuration path"))
	asJSON := fs.Bool("json", false, "versioned JSON")
	want := ""
	if len(args) > 0 && (args[len(args)-1] == "on" || args[len(args)-1] == "off") {
		want, args = args[len(args)-1], args[:len(args)-1]
	}
	if code := recordsParse(e, fs, args); code >= 0 {
		return code
	}
	if !configDefault(e, "records signing", fs, path) {
		return exitUsage
	}
	cfg, err := config.Load(*path)
	if err != nil {
		e.errf("records signing: configuration unavailable or invalid; inspect it privately")
		return exitUsage
	}
	if want != "" {
		if !recordsByPerson() {
			e.errf("records signing refused: turning signing %s is %s", want, recordsNotPerson)
			return exitFailed
		}
		if err := nativelane.SetSigning(cfg.Loop.StateDir, want == "on", recordsNow()); err != nil {
			e.errf("records signing: %v", err)
			return exitFailed
		}
	}
	on := nativelane.SigningOn(cfg.Loop.StateDir)
	key := ""
	if s, err := recordsStore(); err == nil {
		if p, err := s.ReadPublic(); err == nil {
			key = p.Fingerprint()
		}
	}
	if *asJSON {
		out := map[string]any{"version": 1, "loop": cfg.Loop.Name, "signing": on, "key": nil}
		if key != "" {
			out["key"] = key
		}
		return recordsJSON(e, out)
	}
	state := "off"
	if on {
		state = "on"
	}
	fmt.Fprintf(e.stdout, "lane-record signing for %s: %s\n", cfg.Loop.Name, state)
	switch {
	case on && key == "":
		fmt.Fprintln(e.stdout, "this device has no signing key, so records stay unsigned; a person can run: looptender records key create")
	case on:
		fmt.Fprintf(e.stdout, "records written from now on are signed with key %s; records already written are not\n", key)
	}
	return exitOK
}
