package main

import (
	"bytes"
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestPanelAccountClockAdvancesWithoutProviderEvidence(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node unavailable")
	}
	js := strings.ReplaceAll(dockUIText(t, "dock.js"), "\r\n", "\n")
	source := `const fs=require('node:fs');
function progress(stage){fs.writeSync(2,'clock progress: '+stage+'\n');}
progress('started Node '+process.version.slice(0,128));
const assert=require('node:assert/strict');function span(s){return s+' seconds';}
`
	for _, head := range []string{"function accountClockText(mode, at, now, stale, checkAgain) {", "function accountWindowEnded(at, ended, now) {", "function accountSignInNeeded(c) {"} {
		source += jsFunction(t, js, head) + "\n}\n"
	}
	source += `
progress('sign-in assertions');
assert.equal(accountSignInNeeded({auth:{state:'reported_present'}}),false);
assert.equal(accountSignInNeeded({auth:{state:'unchecked'},localAuth:'file_present'}),false);
assert.equal(accountSignInNeeded({auth:{state:'unchecked'},localAuth:'file_missing'}),true);
assert.equal(accountSignInNeeded({auth:{state:'unchecked'},localAuth:'file_expired'}),true);
assert.equal(accountSignInNeeded({auth:{state:'reported_absent'}}),true);
assert.equal(accountSignInNeeded({}),false);
progress('freshness assertions');
const at='2030-03-04T12:00:00Z', now=Date.parse(at);
assert.match(accountClockText('quota',at,now,false,false),/Saved snapshot/);
assert.match(accountClockText('quota',at,now,false,false),/Provider freshness unknown/);
assert.doesNotMatch(accountClockText('quota',at,now,false,false),/Measured/);
assert.match(accountClockText('quota',at,now+1801000,false,false),/Older reading/);
assert.match(accountClockText('quota',at,now,true,false),/Older reading/);
assert.match(accountClockText('retrieved',at,now,false,false),/Provider freshness unknown/);
assert.match(accountClockText('retrieved',at,now+1801000,false,false),/Older reading/);
assert.match(accountClockText('retrieved',at,now+86401000,false,false),/Provider freshness unknown/);
assert.doesNotMatch(accountClockText('retrieved',at,now,false,false),/Measured/);
assert.match(accountClockText('checked',at,now+300000,false,false),/Older check/);
assert.match(accountClockText('checked',at,now+86401000,false,false),/check again/);
progress('reset assertions');
assert.match(accountClockText('reset',at,now-1000,false,false),/Resets in 1 seconds/);
assert.match(accountClockText('reset',at,now,false,false),/passed.*refresh/);
assert.equal(accountWindowEnded(at,false,now-1),false);
assert.equal(accountWindowEnded(at,false,now),true);
assert.equal(accountWindowEnded('',false,now),false);
assert.equal(accountWindowEnded('',true,now),true);
progress('invalid/future time assertions');
assert.match(accountClockText('quota','invalid',now,false,false),/Time unavailable/);
assert.match(accountClockText('quota',at,now-1000,false,false),/device clock/);
progress('assertions complete');
console.log('Advancing age, stale, unknown freshness, reset boundary and missing/future time PASS');
`
	started := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "--input-type=commonjs", "-")
	cmd.Stdin = bytes.NewBufferString(source)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("clock contract: %v; context: %v; elapsed: %s; executable: %q\n%s", err, ctx.Err(), time.Since(started), node, out)
	}
	t.Log(string(out))
}
