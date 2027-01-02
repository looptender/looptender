# Configuration

Use [`keepgoing init`](setup.md) to generate a disabled configuration outside the checkout, or maintain the YAML directly as described below.

A loop's configuration file describes one loop. `init` names it `looptender.yaml`; a file named `keepgoing.yaml`, its name before the tool was renamed, is read the same way, and its contents do not change. Every command that reads a loop takes it with `-c`. Without `-c`, a command reads `looptender.yaml` in the working directory, or `keepgoing.yaml` when only that is there. When both are there as two different files it reads neither and says so (`both looptender.yaml and keepgoing.yaml are in this directory; choose one with -c`), before reading anything, and `doctor` reports the same. `-c` given an empty value, as from an unset shell variable, is not the same as leaving it out: it is refused (`-c was given an empty path`), so a script never acts on whichever loop's file happens to be in its working directory. Releases up to v0.2.0 default to `keepgoing.yaml` only and never look for `looptender.yaml`, so pass `-c` to them.

**Working without `-c` under both releases.** If one directory must serve this release and one from before the rename without `-c`, keep the real file as `looptender.yaml` and make `keepgoing.yaml` a symbolic link to it (`ln -s looptender.yaml keepgoing.yaml`). Both names are then one configuration, read by the name that is the file itself. Do not use a hard link: the first command that changes the file (`fallbacks add`, `routes own`, and the like) writes a new file under the name it was given, which leaves the two names as two different files, and from then on every command run without `-c`, `stop` included, refuses with "both looptender.yaml and keepgoing.yaml are in this directory; choose one with -c". If that happens, remove the name that kept the old content.

**Renaming an existing loop's file.** Nothing needs renaming: a `keepgoing.yaml` keeps working. If you rename one anyway, stop the loop first: a running daemon, and a service or scheduler, keep reading the old path. Until that path exists again, every check fails to read the configuration and does nothing, and that includes carrying out a `stop` you request (checked: a stop requested after the rename was carried out only once the old name existed again). Then change every place that records the full path:

- the loop registry, which the panel, the macOS menu and the client controls read: `keepgoing registry remove --id <id>`, then `keepgoing registry add -c /path/to/looptender.yaml`. Leaving `keepgoing.yaml` as a link does not keep a registered loop: the registry needs the configuration to be a regular file, so the loop reads as unavailable until it is registered again;
- the service: `keepgoing service remove`, then `keepgoing service install -c` the new path;
- the BB plugin's `configs` setting, and any scheduler entry or script.

A symbolic link from the old name does keep a daemon, a service, a scheduler entry and a script that name the old path working until you change them.

Relative paths resolve against the directory holding the file, and a leading `~/` expands to the home directory. This includes `state_dir`, prompt and handoff files, repositories, working directories, and commands written as a path such as `./status.sh`. A bare command name such as `bb` is looked up on `PATH`. Unknown fields are errors. Editors that support JSON Schema can use [schema/looptender.schema.json](../schema/looptender.schema.json); `schema/keepgoing.schema.json`, its earlier name, is kept as an alias of it. Fallbacks have their own file, described in [fallbacks.md](fallbacks.md).

```yaml
version: 1
loop:
  name: example-loop
  state_dir: ~/.local/state/agent-loops/example-loop
  adapter: bb                     # bb | process | claude | codex | cursor, custom (v0.2.0)
  provider: claude-code           # optional for the primary; used in reports
  group: claude-example-account   # quota pool; same-group fallbacks are skipped on a limit
  bb: {thread: thr_example123}
  prompt: Continue the loop.      # or prompt_file
  handoff_file: HANDOFF.md        # optional
  progress: {repositories: [~/src/example-app], stall_after: 30m, min_wake_interval: 60m}
  window: {tz: UTC, days: {Mon: ["08:00", "23:00"]}}
  errors: {max_reprompts: 3, backoff: 10m, failover_on: [rate_limit], wait_if_reset_within: 30m, report_wait_after: 6h}
  fallbacks: fallbacks.yaml
  report: {secret_file: ~/.config/agent-loops/example.env}
  yield: {busy_command: ["./busy-check.sh"]}
  daemon: {interval: 5m, control_poll: 2s}
```

### Where the configuration may live

From v0.7.0. When a route's agent runs in a sandbox that may write some folders, the loop's configuration must be outside them. This covers the configuration file, its fallbacks file and, for a loop that follows it, the standard route list. `init` already puts them in your user configuration directory.

| Route | Folders that count |
| --- | --- |
| Codex with `sandbox: workspace-write`, also when `extra_args` sets it | its working folder, `writable_roots`, `--add-dir` and `--cd` folders, and the temporary folders (`/tmp` and `$TMPDIR`; the route's own `TMPDIR` when its `env` sets one) |
| Antigravity with `sandbox: true` | its working folder and `add_dir` |
| Codex lanes | the loop's lane folders |

`service install`, `start` and a daemon that starts refuse such a location. The message ends with the command to run: `looptender config move`, or `looptender routes own` for the standard route list, which gives the loop its own copy. When the usual folders for the loop are all taken, the command says `--to DIR` and you choose the folder. A daemon that is already running goes on, and `tick` still runs its check. Both note it in the run record, and `status` and `doctor` (`config.location`) warn.

The first check, or a refused `start` or `service install`, records the location and a digest of each of these files in your user state directory (`config-locations/`), not in the loop's own state directory, which the configuration itself names. From then on:

- `start`, `service install` and a daemon that starts refuse that path whatever the file says later. Moving the configuration is what ends it.
- While the files are the same as recorded, checks go on with the warning.
- When a recorded file has changed, no check runs anything it names. The loop is held for you, and `status` and `doctor` give the `config move` command; `doctor` runs none of its other checks. `stop` is always saved. When the path of the loop's state folder now leads to another folder and the loop's own is not known or no longer in its place, it is saved [outside that folder](#a-state-folder-that-was-replaced). For a headless agent (one that runs under looptender's own turn wrapper) it also ends the turn that is running. When looptender starts such a turn, it notes the turn's route, stop key and process in your user state directory (`running-turns/`), not in the loop's own state directory. The stop uses that note; from the loop's saved state it reads only which route is current, and a route that differs from the note means no turn is ended. It leaves the stop request in the folder that turn was started in, reads nothing from the changed file and starts no program. It says the turn ended only once the turn's process group is gone (on Windows, the wrapper process); a program the agent started outside that group may still run. If it is still there after three seconds, it says the turn was asked to end but was not seen to end, and how to end it; the request stays in place. It does not end a running turn on a BB thread, of an agent defined without `can_be_stopped`, that an earlier build started, on another route than the one the loop's saved state names, or when the record of the configuration cannot be read, and neither does a check that reads the changed file (a `tick`, or a daemon started after the edit). Only a daemon that still has the earlier configuration ends the turn, at its next check. Otherwise end it where it runs, for example in BB, or move the configuration and start the loop from the copy: a check then carries out the saved stop. `stop`, Studio and `client review stop` say so. Resuming without moving the file holds the loop again at the next check. Your own edits to such a file, also from Studio, count as changes.

A `tick` that cannot read a changed file as a configuration holds the loop too, and so does one that finds a recorded file, or the configuration itself, gone, or there but not readable (no permission, a folder, a named pipe, a socket or a device in its place, a link to itself). It does not when `config move` copied the configuration elsewhere before, or when the loop's state folder is gone as well. Put your copy back, then resume; a copy that differs from the file on record counts as a change. When the record cannot be read and the configuration does not load either, there is no folder to hold the loop in: the check runs nothing, sets no hold and sends no notice. `fallbacks check`, `routes check --loop`, `lanes spawn`, `adapter check` and a lane started from Studio refuse a changed file. So do `open --launch` and opening a session from Studio, `fallbacks add`, `fallbacks arm`, and the `transfer` commands that ask BB: `preview` (except with `--offline`), `inventory`, `apply`, `recover`, `replace-children` (except with `--discard-pending-successor`) and `reconcile` (except `reconcile show`). `lanes inventory`, `lanes cleanup`, `assignment inventory`, `assignment review`, `complete` when it reviews the assignments, `model-switch set` (also with `--dry-run`), and Studio's move to another provider refuse it too. `model-switch end` removes a waiting request as usual; a switch in force is marked as ended without asking BB, the conversation stays on the switched model or effort until the configuration is moved, and a check then puts it back; the command says so and exits 1. Approving a [lane cleanup](lane-disk.md#cleanup-a-person-frees-what-the-inventory-lists) request that was already filed is refused as well: nothing is removed and the request stays pending. Rejecting it always works. The one edit that does not count as a change is the one `transfer apply` or `transfer recover` makes itself, to a file that was the same as recorded just before. A record that is there but cannot be read counts as a change. The record is found by the file's real path, also when you name the file in another letter case or through a link.

The configuration, the fallbacks file, the routes file, the prompt file and the handoff file must be regular files, or links to regular files. Anything else is refused at once, without waiting for it, so a configuration cannot be passed through a named pipe or a shell's `<(...)`. A configuration, fallbacks or handoff file over 4 MiB is treated as one that cannot be loaded, without being read; the prompt file has the same limit and a routes file has 1 MiB. The error says to put a regular file, or the right file, back.

Every file in a loop's state folder and its turn folders is opened the same way, also to append to it or to lock it, and a record may be up to 64 MiB. Something else in place of one never keeps a command waiting:

- `state.json`: `stop` and `pause` are still saved, in `control.json`, and no check goes on.
- `runs.jsonl` or the incident history: `stop` and `pause` are still saved, `stop --immediately` still carries the stop out, and the command says what could not be written and exits 1.
- `control.json`: `stop` and `pause`, also through `client`, are [saved outside the controls](#holds-saved-outside-the-controls). So does Stop All. Looptender does not put a new file in its place, because the goal, the owner and the caps are in the old one. No check runs anything until you put the file back. A daemon that is running ends, and does not start again by itself when the file is back unless a service manager starts it: run `looptender start`.
- `control.lock`: looptender moves it aside as `control.lock.not-a-file-…`, makes a new one, and saves the stop or pause. A link counts too, also one to a regular file. When it cannot be moved, the stop or pause is [saved outside the controls](#holds-saved-outside-the-controls) and no check starts anything until you remove it.
- Another lock file: the command that needs it says so. Remove it and run the command again; looptender makes a new one.

A turn that is already running goes on, except with `stop --immediately` (also `client stop --immediately`): that still ends a headless agent's turn from the note in `running-turns/`, and says so, also when `control.json`, a lock file or the turn's own records cannot be used. The one exception is `state.json`, because it says which route the turn is on: then the turn goes on until you put the file back or stop it where it runs.

Stop All gives each loop five seconds to save its stop. A loop that has not answered by then is reported as not confirmed, and the others are still stopped.

On Windows a pipe or a device is recognised after it is opened, by the type of the handle, before anything is read from it. Looptender's tests there cover a named pipe for the reader, not each command.

`stop`, `pause` and `status` use the loop's state folder on record when the configuration file cannot be loaded any more, is gone, or was changed and names another `state_dir`. While the configuration file loads and is the same as on record, or is not on record because the agent may not write it, its own `state_dir` is used, also when only a fallbacks file changed or cannot be loaded; so you can move `state_dir` in such a file, and the next check brings the record up to date. When the loop registry names another state folder than the record, they use the one on record and name both. This also covers Studio, `client` and Telegram for a registered loop when the record names the state folder it was registered with; they then offer only pause and stop, and nothing for an archived loop. They say which folder that is, and nothing is written to the one the file names now. [A state folder that was replaced](#a-state-folder-that-was-replaced) describes what happens when the path itself leads to another folder. Put `state_dir` back before you start the loop from a moved copy, because a saved stop stays in the folder on record. `status` then shows only what the records hold if the file cannot be loaded. Without a record, for example for a loop on a BB thread, or when the record cannot be read, they use the folder the configuration file names, also when only its fallbacks file cannot be loaded. If the configuration file cannot be loaded either, they use the state folder the loop registry names for that file, and say so. That registration may be older than the file, so the stop or pause is saved [outside the controls](#holds-saved-outside-the-controls) as well, with a message that says where; once the configuration loads again, the next check moves it into the folder the file names. When that second save fails, the message says so and the command exits 1. When only the fallbacks file cannot be loaded, and the file names another state folder than the registration, nothing is written to either folder and the stop or pause is saved outside the controls. For a loop that is not registered, or when a link to another folder is in place of the registered state folder, the stop or pause is [saved outside the controls](#holds-saved-outside-the-controls). A loop whose controls are a [local control record](operations.md#restrictive-local-controls) takes `stop` and `pause` in the same cases, whatever changed in the file, as long as the record was made for that configuration path or the loop is registered with that path and state folder; everything else still needs the configuration the record was made for. Of the other surfaces only `client` does the same: Studio and Telegram offer nothing for such a loop while its configuration is changed.

When the configuration of one loop was replaced by a link to the file of another loop, `stop` and `pause` hold the loop whose path you name, not the one the link leads to: they use its own record or registration and leave the other loop's folder alone. Nothing starts from the linked file while the hold is in force. A hold saved for the other loop outside its controls holds the linked file as well. Put the loop's own file back before you resume it.

When the file is gone, name it as it was spelled: a path in another letter case finds no record then.

`resume`, `await-user`, `complete`, `enable`, `disable`, `archive`, `unarchive`, `display-name`, `wait`, `retarget`, `session reset`, `session clear-unconfirmed`, `report flush` and `report resume` refuse a changed file that names another state folder than the one on record, and write to neither, because that folder may be another loop's.

`stop`, `pause`, `status`, `config move` and rejecting a request never refuse because a file changed. `config move` does refuse, and changes nothing, when the path is a link to another loop's configuration, that is, when the file it leads to has another loop's record or registration. Reviewing a stop, also for every loop, does not count the lanes. With the same state folder, `await-user` and `complete` save the hold or the completion, and `afk` saves the away state, but they do not use the report channel the file names, and say so. When that was the only channel, `afk` asks for Touch ID or the password as it does with no channel. Away notices and digests, also those another loop's check sends, skip that channel, and Studio and `accounts use` do not ask BB about that loop's account.

What this does not cover:

- An edit made before the first check on a build with this record is not noticed: that check records the file as it finds it. A deleted record looks the same as a first check.
- BB threads are only warned about, and nothing is recorded for them.
- A script beside the configuration, such as one that `busy_command` runs, and the prompt file can still be edited while the configuration stays the same. Keep them outside the agent's folders too.
- On macOS the user state directory and the usual configuration folder have the same parent (`~/Library/Application Support/looptender`). An agent that may write that parent may write the record as well, and gets only the warning.
- Other commands, such as `assignment show` and `transfer supersede`, read the file as it is. `retarget` does too, but does not update a BB thread from a changed file: it refuses a BB route that sets a model or an effort, whether or not the file names a `bb.cli`. While the outcome of starting a new thread is unknown it refuses to run a `bb.cli` that the changed file names, or with `--discard-pending-thread` goes on without asking.

It is only a warning when:

- the file is the prompt file;
- the configuration does not say whether the agent may write there: a Codex route with no `sandbox`, or with `workspace-write` in one place and a wider mode such as `danger-full-access` in another, or a BB thread whose project holds the file;
- the agent may write every usual folder for these files, for example when its working folder is your home folder. Name a smaller working folder;
- the standard route list gives this loop no route to copy.

A BB thread's loop that names no project in `progress.repositories` cannot be checked; `status`, `start` and `doctor` say so.

### A state directory the agent can write

From v0.7.0, the folders in the [table above](#where-the-configuration-may-live) also count for the loop's `state_dir` and for Looptender's per-user state directory, because an agent that can write one of them can change its own stops, holds and records.

- `init` refuses a loop whose Codex route gets `sandbox: workspace-write`, as with `--agent-permissions edit`, when one of these directories is in a folder that route may write, the temporary folders included. Choose another `--directory` outside them, or other permissions for the agent.
- `status` and `doctor` (`sandbox.state_folder`) warn about it for an existing loop, with the folder and what to do. They look at the routes that are enabled, including Antigravity routes with `sandbox: true`, which `init` never sets. The loop keeps running, and `start` does not refuse it. Looptender has no command that moves a state directory: set up the loop again with a `state_dir` elsewhere, or change the route so that its sandbox cannot write there.
- When the configuration does not say whether the agent may write there, `init`, `status` and `doctor` only warn: a Codex route with no `sandbox`, or with `workspace-write` in one place and a wider mode such as `danger-full-access` in another, or a BB thread whose project holds the directory. `workspace-write` together with `read-only` counts as `workspace-write`.
- When nothing is found, `doctor` says so for the sandboxed routes only. A route without a sandbox is not checked, and it says that too.

As a precaution, the temporary folders count even when Codex's own settings or the route's `extra_args` leave them out of its sandbox. This also applies to [content filters](native-lanes.md#content-filters-that-stand-alone): a filter in a temporary folder can stop a lane on any route of the loop, also one that does not use Codex.

A route without a sandbox, or with a read-only one, is not checked unless the location was recorded earlier. A sandbox mode or folders that Codex gets from a profile (`--profile` or `-p`), a permission profile or its own `config.toml` are not seen. Symbolic links are followed. A hard link is not seen: a configuration outside the agent's folders that is the same file as one inside them passes. The check compares locations; it does not read file permissions.

#### A state folder that was replaced

Looptender compares the real path of a loop's state folder with the one it knows before every check, before a start, and before it saves a stop or a pause. It knows the folder from the loop registry, when the entry names the real path of the folder that `state_dir` leads to, or else from the record described above, which keeps its real path. When the path in `state_dir` leads to another folder:

- No check runs, also when the configuration is unchanged. A daemon keeps waiting and goes on by itself once the path leads to the loop's own folder again, if the loop is not held.
- `start`, `service install` and a daemon that starts refuse.
- If the loop's own folder is still at its real path, a stop, a pause and the hold for you are saved there. Otherwise `stop`, `pause`, `client stop` and `client pause` save it in your user state directory (`saved-holds/`), under the configuration's real path, and say so. No turn is ended: `stop --immediately` saves the stop, says that the turn has to be stopped where it runs, and exits 1. `status` exits 1 and says where the path leads. Studio's Stop, Pause and Stop all save nothing for such a loop; they say so and give the command that does.
- A stop and a pause saved this way both count. They are moved into the loop's controls before anything can start, as soon as the loop's own folder is known again. One `resume` after that ends them and names them. [Holds saved outside the controls](#holds-saved-outside-the-controls) says how they are found again.
- Looptender announces the hold once: through the loop's own report channel when the configuration is unchanged and the channel is a webhook, chat or push service that needs nothing from the loop's state folder (not Sessionpipe or BB push), and, while you are away, through its own paired Telegram channel.
- Nothing is written to the folder the path leads to, because it may be another loop's.

To go on, put the loop's own folder back at that path, then resume if the loop is held. If the folder that is there now is the loop's own, because you moved it or `state_dir` is a link, register it again. `stop`, `pause`, `status`, `start` and `doctor` print these commands with the loop's own ID and paths:

```sh
looptender registry remove --id ID
looptender registry add -c /private/example-app/loop/looptender.yaml
looptender resume -c /private/example-app/loop/looptender.yaml
```

If the configuration is on record, checks go on after that, but the next `start` still refuses it, because the agent may write the folder it is in. Move it with the `looptender config move` command that `doctor` prints, and start the loop from the copy.

#### Holds saved outside the controls

When a stop or a pause cannot be saved in the loop's own controls, `stop`, `pause`, `client stop` and `client pause` save it in your user state directory (`saved-holds/`), say so and exit 0. That is so whatever the reason: the loop's own state folder is not known, `control.lock` cannot be opened, another process keeps it locked for more than two seconds, the disk is full, `control.json` is damaged, or the configuration cannot be loaded. Studio and Telegram do the same, for one loop and for all loops. Their review and result say that the hold is saved outside the controls and why, and the loop then shows the saved hold. Stop All and Pause All leave out only a loop under a local control record, which only its own coordinator changes.

- Every check reads these files before it starts anything. As soon as the controls can be written, the check moves the hold into them. Until then nothing starts, the check exits 1 and names what is in the way with a command that ends it, and a check that finds a stop still ends the running turn. `stop --immediately` ends it at once.
- Each stop or pause is a file of its own, which looptender does not change afterwards. It holds every loop with that name and every loop that uses the stopped loop's configuration file or state folder. Only a separate loop that was registered at that moment is left out: [what a stop holds](operations.md#what-a-stop-holds) has the whole rule.
- When the configuration names another loop, with another name and another state folder, checks of this file start nothing and say for which loop the hold is. `resume -c` with this file lets the other loop run from it. The first loop stays held: the reply names it and prints the command that resumes it once the file is its configuration again. Studio and Telegram say the same for that loop. `stop` and `pause` with such a file are for the loop it names now; they say so and give the `client` command for the registered one.
- `status`, `doctor` and `registry add` name the newest saved hold they find, for which loop and configuration it was saved, when, and in which file, and say how many earlier ones there are. One `resume` ends all of them for that loop and names them. It writes that in `saved-holds.json` in the loop's own state folder, before it changes the controls. When that cannot be written, nothing is resumed, the loop stays held, and the reply says what is in the way. A hold that is missing from the controls without a resume is put there again by the next check. `resume` does not change a [local control record](operations.md#restrictive-local-controls); for such a loop `status` gives the commands that end the hold for that loop alone: [withdraw the claim](operations.md#local-claim-enrollment-unreleased-macos-and-linux), `resume`, and enroll the loop again. Enrolling needs a person's approval in the dock, with the system's presence check. The saved files stay, because they may hold copies of the project. You can delete one when no copy is left that should stay stopped: a loop it held may run after that.
- A stop with `--lanes` counts as moved into the controls only when they hold that request for the lanes or a later one. So it still reaches the lanes when the loop was stopped before. An earlier request never replaces a later one.
- When a saved file cannot be read, no loop on this computer starts. `status`, `doctor` and Studio on this computer name the file and print a command: `stop` for the registered configuration it was saved for, or else the one that moves it aside, which ends the hold in it for every loop, so a loop it held may then run. When that registered configuration names another loop now, the message says that `stop` is for the loop it names. Telegram gives the file's name, or the folder's when that is what cannot be read, and says to run `status`. `stop` for the configuration it was saved for moves it aside and saves a stop again. A stop saved while such a file is there leaves no loop of that name out. When something other than a folder is at `saved-holds`, or it cannot be read, no loop starts either, and the message names it with the command that moves it away or opens it. The same goes for a link there, or above it, that leads to a place that cannot be reached, such as a disk that is not connected: put that back.
- `config move` keeps a saved hold: the loop is found again by its state folder and its name.
- v0.6.0 does not read these files. If you go back to it while a hold is saved there, that hold does not count until you run a newer version again.

A link as `state_dir` itself is accepted when the loop registry has the real path of the folder it leads to, which is what `looptender registry add`, Studio and an approved handoff store, or when the record already has it. The record then learns it at the next check. An entry that names the link itself, as Studio's coordinator launch and an approved handoff stored it before, does not say which folder is the loop's own: such a loop runs nothing until it is registered again as above.

The same holds for a link higher up in the path of `state_dir`, such as `~/projects` that leads to another disk. When the registry or the record has the loop's real folder, that folder is used, and a path that no longer leads there is refused. When neither has it, the loop is held until you register it. A resume alone does not end that hold, and says why. Two kinds of links never hold a loop: one that is also on the way to the configuration file itself, because the configuration moves with it, and one that only the system can change, such as `/var` and `/tmp` on macOS or `/var/run` on Linux. A folder reached through a link of the first kind is used without being recorded. On Windows only a link directly under the drive's root counts as the system's.

`control.lock` in a loop's state folder has to be a plain file. When something else is there (a link, a pipe, a folder), Looptender moves it aside as `control.lock.not-a-file-…` in the same folder and makes the lock fresh, so a stop or a pause is saved. When it cannot be moved, checks start nothing and say why.

On macOS and Linux a stop or a pause is written relative to the folder that was opened and compared, so a folder that is replaced at that moment does not receive it. On Windows it is written by path. A check does not have that protection: a folder replaced while a check is already running is seen at the next one.

### Moving a configuration

```sh
looptender config move -c /private/example-app/loop/looptender.yaml --to /private/example-loops/example-app
```

This copies the configuration, and its fallbacks file, prompt file and prompt policy record when they are beside it or in a folder the sandboxed agent may write. Relative paths in the copies become absolute, so they still name the same files; comments are kept, but the layout of the YAML can change. An argument of `network.command`, `yield.busy_command`, a command probe without a `workdir`, or a `process` command that names an existing file beside the configuration becomes absolute too; when such a name is inside a longer argument, such as `sh -c "./busy.sh"`, the move is refused and names it. The copy must read the same as the original, or nothing is changed. The state directory stays where it is.

A generated prompt names the configuration in its `complete` and `await-user` commands. Its copy names the new file, keeps the task and its policy version, and still follows policy updates if it did before; such a prompt is copied wherever it is. Text you wrote is not rewritten: a prompt or task, or a command rule in `extra_args`, that names the old file is listed for you to change (`namesPrevious` in the JSON).

Read the copy before you use it: it holds whatever an agent wrote in the old file. Look at every program and command, `extra_args`, `env`, and the sandbox and permission settings. The new folder is refused when a sandboxed agent of the loop may write it, and gives a warning when it is any other agent's folder. If the loop was held for a change, start it from the new file, then resume it.

The loop registry then names the new file. If the registry cannot be read or changed, for example because another loop's entry is invalid, the files are still copied and the command says how to correct the entry later (`registryProblem` in the JSON). The command prints the new `-c` path. It changes no loop control and can be run from any terminal. The old files are kept. A running daemon, a service, a scheduler entry, a script or the BB plugin's `configs` setting uses the old path until you change it; for an installed service the command prints how to replace it. `--json` prints the result as one object.

## loop

| Field | Required | Meaning |
| --- | --- | --- |
| `name` | yes | Lowercase letters, digits, and hyphens. It appears in every event and report. It is the loop's ID and is never changed after setup. From v0.7.0 the ID that setup proposes holds the project and the role only, never a provider or a model ([names](glossary.md#names)); a name you type is used as typed. |
| `state_dir` | yes | Where control, state, health, log, lock, and turn files live. Keep it outside any repository, and outside every folder a sandboxed agent of the loop may write: [`init` refuses such a folder](#a-state-directory-the-agent-can-write). |
| `adapter` | yes | `bb`, `process`, `claude`, `codex`, or (v0.2.0) `cursor` or `custom` ([an agent defined in configuration](#an-agent-defined-in-configuration)), with the matching block below. Since v0.3.0: `sessionpipe`, an [observed target](#sessionpipe-observed) with wakes off by default, and `antigravity`. From v0.6.0: `acp`, a [generic stdio ACP agent](#generic-acp-agent). |
| `provider`, `group` | no | `group` defaults to `provider`, then to `primary`. Set `group` so a limit on this account skips fallbacks that share it. |
| `account` | no | The [accounts catalog](accounts.md#say-which-account-a-route-uses) ID of the account you state this route uses. Your statement only: never set or derived by looptender, and it changes nothing about how the loop runs. `validate` and `doctor` compare it with the catalog. A fallback in `fallbacks.yaml` and a route in the standard list take the same field. |
| `billing` | `subscription` | Who pays for this route's turns: `subscription` (a plan login with usage windows), `metered` (a provider API or gateway key, billed per token or from prepaid credit) or `local` (a model server on this machine). `metered` and `local` apply only to a headless Claude Code route with its own account directory (`claude.env.CLAUDE_CONFIG_DIR`); Looptender compares the declaration with that directory's `settings.json`, and a fallback that is looser than it is left out (`billing_mismatch`). A loop whose first route is `metered` is refused (`metered_not_allowed`) unless `metered` below allows it. See [API routes](api-routes.md). A fallback in `fallbacks.yaml` and a route in the standard list take the same field. |
| `metered` | none | The metered routes this loop may use: `daily_ceiling_usd` across all of them, and `allow`, a list of `route` (a route ID, or `primary`) with its own `daily_ceiling_usd`. US dollars per UTC day, estimated; both ceilings are required. A person must also run `looptender metered approve`. See [Allow a metered route](api-routes.md#allow-a-metered-route). |
| `prompt_goal` | `false` | Explicitly append the latest private goal specification and revision to automatic messages, including handoffs. A valid goal for this loop is required before sending. See [current goal context](goals.md#current-goal-context-in-wake-messages). |
| `memory` | absent | Optional resource mapping (v0.4.0) for manual selected-config inspection. No runtime prompt, hold, timer or enrollment effect. See [memory resources](#memory-resources). |
| `pr_backlog` | off | v0.3.0. Explicit repository/WIP policy consulted only for an already-selected ordinary wake, using bounded cached GitHub reads. No extra wakes or branch-creation enforcement. [`init` can write it](setup.md#limit-open-pull-requests) for a new loop (unreleased). See [PR backlog](pr-backlog.md). |
| `prompt_context` | `false` | Append the loop's supervision context, as `context -c` prints it, at the end of wakes, nudges, re-prompts and handoff briefs: with every brief, and otherwise only on the first send after it is turned on, after a control save (enable, resume, a change of owner), when the context changes, or into a new headless conversation. Never to the notice-only lane-error wake. Since v0.3.0. See [supervision context in sends](operations.md#supervision-context-in-sends). |
| `lane_routes` | none | From v0.7.0. Only for an observed loop (`adapter: sessionpipe`): at most 8 headless routes, each with an `id` (not `primary`), `adapter: claude` or `adapter: codex` and that adapter's keys, used for [Looptender lanes](native-lanes.md#lanes-for-an-observed-coordinator) and for nothing else. Never a fallback, a handoff target or a route of the loop. `validate` refuses the key on any other loop, and a build before v0.7.0 refuses a configuration that has it. |
| `lanes_own_folders_only` | `false` | From v0.6.0. `true`: a native lane does not inherit its route's writable folders, so a Claude Code lane drops every `--add-dir` in the route's `extra_args`, and an exact `Edit(//STATE/native-lanes/*/out/handoff.json)` or `.../report.md` rule is narrowed to that lane's own folder; every other rule stays as written. `init --role coordinator` writes `true`. Without it, a lane gets the route's `extra_args` exactly as configured, as before, and `validate` and `doctor` print one warning when native lanes are on with a Claude Code route that has `--add-dir`. Codex lanes never get `writable_roots` or `network_access` either way. |
| `prompt_goal_on_change` | `false` | With `prompt_goal`, send the goal in full only on the first send to a conversation, after a goal revision, a target change, a new conversation (such as after `session reset`), a failed full send, a changed [working agreement](working-agreement.md#how-it-reaches-the-coordinator-and-its-lanes), 12 short sends or 4 hours; otherwise send one fixed line naming the goal ID and revision as unchanged. Requires `prompt_goal: true`. Handoff and switch-back briefs always carry the goal in full. See [sending an unchanged goal once](goals.md#sending-an-unchanged-goal-once). |
| `goal_text_file` | unset | With `prompt_goal`, the text of the goal a person confirmed, sent with every full copy of the goal. Only `goal.md` in the loop's own `state_dir` is accepted, so with `state_dir: state` the value is `state/goal.md`. Looptender sends it only while it matches the digest recorded when it was stored; otherwise it sends nothing and holds the loop for a person. Requires `prompt_goal: true`. Nothing writes this file yet. See [the goal in the person's own words](goals.md#the-goal-in-the-persons-own-words). |
| `prompt` or `prompt_file` | one of them | The text sent on wake, nudge, and re-prompt. Stored files use the [4 MiB UTF-8 admission contract](setup.md#prompt-file-limits-and-recovery), independently of final-message/provider limits. The file is read on every send, so you can edit it while the loop runs. A `sessionpipe` target is sent nothing and must have neither. |
| `handoff_file` | no | Sent to a fallback when it takes over. When the file is missing, a brief is generated. |
| `switch_back` | no | Returns the loop to the most preferred available route (the primary, or a fallback before the current one) at a turn boundary once an exact probe passes, with growing probe spacing, a daily probe cap and a minimum time on a route. Off by default. See [fallbacks.md](fallbacks.md#switching-back). |
| `switch_at` | no | Optional fraction in `(0, 1]` of any reported quota window at or above which the loop switches to a confirmed fallback at turn end (since v0.3.0; `0` disables it). |
| `hold_at` | no | From v0.6.0 (fixture-tested only). Optional quota hold threshold for loops with no fallback: `share` (required, finite number in `(0, 1]`) and optional `window` (`^[A-Za-z0-9._:-]{1,64}$`). Holds the loop for a person (`await_user`) at an idle turn boundary when no fallback is available and a fresh reading for the named window (or highest active window when `window` is omitted) reaches `share`. Fails closed when the reading or named window is absent, expired, or stale; never interrupts an active turn and never overrides `stop`, `pause`, `disable`, `complete`, `await_user`, refusal holds, or budget limits. |
| `routes` | no | `standard`: follow the person's [standard route list](routes.md) instead of a `fallbacks` file. v0.2.0. Excludes `fallbacks`; for `bb`, `claude` and `codex` loops. |
| `routes_allow` | no | With `routes: standard`: `[new_conversation]` lets a standard route that starts a new conversation apply to this loop. Off by default. |
| `route_profile` | no | With `routes: standard`: the name of a [profile](routes.md#profiles) in the standard list. The loop resolves only that profile's routes, in its order, and never falls back to the whole list. From v0.6.0; every build that reads the loop must know it. |
| `probe` | for switch-back and timing | How to probe the primary, with the same fields as a candidate's `probe`. The kind defaults from `provider`. |
| `timing` | no | Usage-aware timing. Off by default. It probes the first route on a schedule to collect usage readings of its allowance and, with `steps`, moves a BB loop between routes on its own thread at turn boundaries. See [timing](#timing). |
| `refusal` | no | `ask_after`: how many refused turns in a row ask a person (default 10, `0` never). See [refusal](#refusal). |
| `model_policy` | no | Since v0.5.0. Your model and effort policy for this loop's own conversation and the lanes under it, reported by `status` and `doctor` and checked when setup, a transfer, `replace-children` or `fallbacks add` chooses a model. It never moves a loop. See [model_policy](#model_policy). |

## Memory resources

A supplied `loop.memory` mapping lets the manual memory reader find an existing
coordinator-owned WORK register. It does not open the resource during ordinary
config parsing, start supervision, edit WORK or supply runtime evidence. It works
with any normally valid configured adapter, including process/custom; it adds no
init planner or writer.

```yaml
loop:
  # Other required loop fields remain necessary.
  memory:
    version: 1
    work_file: notes/WORK.md
    work_id: example_scope
    previous_file: notes/HANDOFF.md  # optional existing checkpoint
```

`version` must be 1. `work_id` starts with an ASCII letter and contains at most
64 ASCII letters, digits, underscores or hyphens. Paths must be nonempty valid
UTF-8, at most 4096 bytes, without NUL, CR or LF. The same bounds apply after
resolution. Relative YAML paths resolve from the originally selected config
location, with the existing `~/` expansion; they are not based on a symlink's
target or the caller's working directory. The primary JSON schema describes the
shape; Go enforces the UTF-8 byte bound (schema string lengths count characters).
Unknown fields remain errors under the existing parser.

Absent `memory` and `memory: null` mean no mapping. Absent `previous_file` and
`previous_file: null` mean no checkpoint. Present-empty paths or ID are invalid.
Parsing is portable, but selected-config execution currently refuses on Windows
before config capture, WORK, staging or Python. Pure validation does not prove
that a resource exists, is private or is usable by the memory helper.

```sh
looptender memory inspect -c /private/example/loop.yaml
looptender memory brief -c /private/example/loop.yaml --private
```

These commands require strict private config acquisition and check the expected
register ID within the canonical WORK acquisition. A loop following standard
routes also needs an explicit `--standard-routes /private/example/routes.yaml`;
no ambient list is selected. See the [memory command contract](project-work.md#selected-config-memory-reader)
for unavailable reasons, recapture and direct-WORK compatibility.

Old configs without this field remain compatible. A config containing `memory`
(including null) is rejected by older readers that do not know the field. Do not
add it to an existing live configuration until every potential reader is known
compatible; this increment performs no migration, service update or installation.
A new executable or successful validation alone does not identify old daemon,
service, scheduled or copied readers. Normal setup writers, existing-loop upgrade
and recurring all-loop consumption remain separate acceptance work.

## bb

| Field | Default | Meaning |
| --- | --- | --- |
| `thread` | required, unless `new_thread` | The BB thread id. |
| `new_thread` | `false` | Fallback candidates only, v0.2.0. Instead of `thread`: a handoff to this candidate creates a new BB thread on the candidate's `provider`, with `model` and `reasoning`. Requires `provider`. See [hand off to a new conversation](fallbacks.md#hand-off-to-a-new-conversation). |
| `switch_in_place` | `false` | Fallback candidates only. Change the loop's own thread to this `model` and `reasoning`, verified before and after. See [switch in place](fallbacks.md#switch-in-place-on-the-same-thread). |
| `lanes` | `stay` | Unreleased. With `switch_in_place` only: `same` also changes a lane that stopped at a usage limit to this step's `model`, in its own conversation, and tells it to continue. Needs `model`. See [move lanes at a limit too](fallbacks.md#move-lanes-at-a-limit-too). |
| `lanes_return` | `back` | Unreleased. With `lanes: same` only: `back` puts a lane that was moved to this step back on the model and effort it had once that limit has passed; `stay` leaves it on this step's model. See [lanes go back again](fallbacks.md#lanes-go-back-again). |
| `project`, `environment` | the continued conversation's | With `new_thread` only: where the new thread is created. |
| `permission_mode` | `accept-edits` | With `new_thread` only: `accept-edits`, `auto` or `full`. Always passed to `bb thread spawn`, so the new thread never takes a project default. `accept-edits` asks before anything but file edits. |
| `replace_blocked_children` | `true` | With `new_thread` only: after the handoff and the child move, start successor threads on this provider for child lanes blocked on another provider's usage limit. `false` turns it off. See [replace blocked child lanes](fallbacks.md#replace-blocked-child-lanes). |
| `child_model`, `child_reasoning` | the candidate's `model`, `reasoning` | With `new_thread` only: the successor threads' model and reasoning (`child_reasoning` needs `child_model`). |
| `child_permission_mode` | `accept-edits` | With `new_thread` only: the successor threads' permission mode, lowered to a replaced lane's own when BB reports a more restrictive one. |
| `move_children` | `true` | With `new_thread` only: after the handoff, move the direct child threads of the conversation being left to the created thread, and back on an automatic switch-back. See [child threads](fallbacks.md#child-threads-follow-the-handoff). |
| `children.retry_errored` | `false` | v0.2.0. Opt in to [lane recovery](operations.md#lane-recovery): ask BB to retry the failed turn of a lane that was seen working and then failed with a connection, overload or unknown error. It does nothing else to a lane. Per lane it uses `errors.max_reprompts` attempts spaced by `errors.backoff`. |
| `children.max_per_check` | `5` | With `retry_errored`: lanes worked on in one check. With `lanes: same` on a step, also lanes looked at in one check to move them or put them back. `1` to `20`; `0` means the default. |
| `children.max_per_episode` | `20` | With `retry_errored`: retries for one failure across all lanes. With `lanes: same` on a step, also lane moves in one day. `1` to `100`; `0` means the default. |
| `children.record_models` | `false` | v0.4.0. Opt in to recording which provider, model and effort level each direct lane was started with, counted by `status`: [what lanes were started with](operations.md#what-lanes-were-started-with). It reads two typed fields of each lane's first turn request, at most 4 lanes a check. A lane's log is otherwise read only with `retry_errored` or with `lanes: same` on a step. It acts on no lane and feeds no decision. A build from before this key refuses a configuration that sets it. |
| `cli` | `bb` | Path to the bb executable. |
| `model`, `reasoning` | none | Applied with `bb thread update` before the first message after a handoff to this agent. |
| `retry_signal_ttl` | `15m` | How long a provider `willRetry` notice keeps suppressing recovery without newer evidence: the newest notice on an errored thread, the newest provider or system log event on an active one, or a rate-limit notice's structured reset. Minimum `1m`. See [stale retry notices](operations.md#stale-retry-notices). |

## process

For an agent inside a virtual machine, [Run an agent inside a smolvm machine](smolvm.md) has a worked setup with status, send and stop scripts.

| Field | Default | Meaning |
| --- | --- | --- |
| `status_command` | required | argv. Prints a JSON status object on stdout. |
| `resume_command` | required | argv. Receives the prompt on stdin and the mode, `auto` or `queue`, in `LOOPTENDER_MODE` (and in `KEEPGOING_MODE`, its [earlier name](#environment-variables)). |
| `stop_command` | none | argv. Without it, a stop request means nothing more is sent. |
| `exit_codes` | none | Map from a status-command exit code to an error class, for example `{75: rate_limit}`. A mapped code is an error of that class whatever the command prints. For a code that is not mapped, see [when the status command fails](#when-the-status-command-fails). |
| `env` | none | Extra environment variables for all three commands. |
| `timeout` | `20s` | Per command. |
| `turn_end_poll` | `30s` | From v0.7.0. How often the daemon runs `status_command` between checks while a turn may be running, so that the next check comes soon after the turn ends ([early checks](operations.md#early-checks-at-a-turns-end)). `0s` turns it off; otherwise at least `15s`. |

A build from before `turn_end_poll` refuses a configuration that has the key. Remove it before you go back to one.

On Windows, a command can be a batch file (`.bat` or `.cmd`), in a folder whose
name has spaces or characters such as `,` and `&`. `&`, `|` and `%` in an argument
start no second command and are not replaced. A program the batch file calls with
`%*` at the end of the line receives each argument exactly as you wrote it. Inside
the batch file itself, `%~1` is right for an argument without a double quote. A
command with a line break or another control character in an argument, or longer
than 8,191 characters once quoted, is refused with an error, because `cmd.exe`
cannot take it. `cmd.exe` runs without its `AutoRun` command.

The status object looks like this:

```json
{"state": "idle", "errorClass": "rate_limit", "queued": 0, "background": 0, "gone": false, "awaitingInput": false, "endedSecondsAgo": 12}
```

`endedSecondsAgo` is optional (from v0.7.0; earlier builds ignore it): how many whole seconds ago the last turn ended, with `idle` or `error`. Take both times from the clock where the agent runs. Looptender uses it to see that a turn was not [a short one](operations.md#when-early-checks-stop), to notice a turn that began and ended between two reads, and to label [idle wakes and the prompt cache](#idle-wakes-and-the-prompt-cache). Leave it out when you do not know it: a negative number, or more than a year, is ignored.

`state` is one of `active`, `idle`, `error`, `stopping`, or `pending`. Common synonyms are accepted too: `running`, `busy`, and `working` mean active, `completed`, `done`, and `waiting` mean idle, `failed` means error, and `queued` and `starting` mean pending. While it reads `pending` nothing is sent, and `status` and `doctor` show [for how long](operations.md#when-the-agent-stays-pending) (from v0.6.0). Anything else is `unknown`: nothing is sent, the check is counted as one that could not read the agent, and an outage of 15 minutes or more [is reported](operations.md#when-the-agent-cannot-be-read) (from v0.6.0). `awaitingInput: true` means the session is blocked on a person, and nothing is sent to it. `errorClass` is read only when the state is `error`. It may be a class name or a well-known code such as `429`. Stderr is never captured.

### When the status command fails

A status command that exits non-zero has often not reached the agent at all: a virtual machine, container or remote computer did not answer. What the check does depends on the exit code and on stdout:

| The command | Read as | What the check does |
| --- | --- | --- |
| exits with a code in `exit_codes` | `error` of the mapped class | the ordinary [error rules](#errors) for that class |
| exits non-zero with another code and does not report an error | `unknown`: the read failed | records `could not verify state; no action taken`. Nothing is sent, no route changes and no hold is set. |
| exits non-zero with another code and prints a status object whose `state` is `error` | `error` of class `unknown`; `errorClass` is not read | the ordinary error rules |
| exits 0 without a JSON status object, runs past `timeout`, or cannot be started | `unknown`: the read failed | as in the second row |

The second row covers no output, text, an object without a recognised `state`, and an object that contradicts the exit: any state other than `error`, or `gone` or `awaitingInput` set to true. No part of such an answer is used. Print a status object and exit 0 to report any state, including an agent that failed: `{"state": "error"}`. Exit non-zero with no output when the agent could not be asked.

The second row is from v0.6.0. Through v0.5.0 such an exit was an error of class `unknown`, so looptender re-prompted an agent that might still be working and then held the loop for a person. If your status command uses a bare exit code to say that the agent failed, map the code to keep that: `exit_codes: {1: unknown}`.

While the read keeps failing, `status` prints `failed checks: N in a row since <time>`, `doctor` warns with `supervisor.failed_checks`, Studio and the menu show the loop's checks as failing, and a loop whose `report` section includes `error` gets [one report per outage](operations.md#when-the-agent-cannot-be-read), not one per check. Nothing sets a hold or escalates after a number of failures. See [exit codes for external schedulers](operations.md#exit-codes-for-external-schedulers).

## claude

looptender runs `claude -p --output-format json` itself, one turn per send. Each turn after the first resumes the saved session.

| Field | Default | Meaning |
| --- | --- | --- |
| `workdir` | required | Where the agent runs. |
| `cli` | `claude` | Path to the executable. |
| `model`, `effort`, `permission_mode` | none | Passed through as flags. A `CLAUDE_CODE_EFFORT_LEVEL` variable in the supervisor's environment or in `env` [overrides `effort`](routes.md). |
| `max_budget_usd` | none | Passed as `--max-budget-usd`: a cap on each turn, not on the loop. [What happens when a turn reaches it](operations.md#a-turn-stopped-by-its-spending-cap). |
| `extra_args` | none | Appended as is. A native lane on this route gets them exactly as configured. From v0.6.0: with `loop.lanes_own_folders_only: true`, the lane drops every `--add-dir` here and narrows the two wildcard lane-handoff `Edit` rules to its own folder. |
| `env` | none | Environment overrides for fresh and resumed turns, inherited by probes. For separate accounts, set `CLAUDE_CONFIG_DIR` (Claude) or `CODEX_HOME` (Codex). Values are literal; use absolute paths. A key-shaped name is refused (see below). |

A Claude Code session Looptender starts (a loop's or lane's turn, a check of any Claude Code route, an owned schedule's session, a Studio Ask turn) does not inherit the variables that bill it away from the account directory's own login or key: `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_PROFILE`, the Workload Identity Federation pair and the `CLAUDE_CODE_USE_*` provider switches. Looptender removes them from the environment it passes on, whatever the route's billing; `ANTHROPIC_BASE_URL` is passed on, and a provider switch the route's own `env` sets is kept. `doctor` names what was removed. A metered or local route takes its key from its account directory ([API routes](api-routes.md)).

Every `env` in Looptender's files (an agent's, a defined agent's, a probe's, a fallback's, a route's) refuses a key-shaped name: `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `OPENAI_API_KEY`, `CODEX_API_KEY`, `XAI_API_KEY`, `OPENROUTER_API_KEY`, `CLAUDE_CODE_OAUTH_TOKEN`, `CURSOR_AUTH_TOKEN`, `AWS_SECRET_ACCESS_KEY`, `AWS_SESSION_TOKEN`, `AWS_BEARER_TOKEN_BEDROCK` and any name ending in `_API_KEY`, compared in upper case with surrounding spaces removed, because a Looptender file never holds a key. The error names the variable, never its value. Another name ending in `_TOKEN`, `_KEY` or `_SECRET` is allowed, with a warning by name in `validate` and `doctor`.

## codex

looptender runs `codex exec --json` itself, one turn per send. Later turns resume the session with `codex exec resume`.

| Field | Default | Meaning |
| --- | --- | --- |
| `workdir` | required | Where the agent runs. With `sandbox: workspace-write`, `init` refuses a folder that contains Looptender's per-user state directory, such as the home folder, or the loop's own `state_dir` ([more](#a-state-directory-the-agent-can-write)), and [a lane needs](native-lanes.md#git-folder-outside-the-sandbox) the repository to be this folder or outside it. The same holds for `writable_roots`. |
| `cli` | `codex` | Path to the executable. |
| `model` | none | Passed as `-m`. |
| `sandbox` | none | Passed as `-s` on the first turn, and as a `sandbox_mode` override on resumed turns. |
| `skip_git_repo_check` | `false` | Passes `--skip-git-repo-check`. |
| `writable_roots` | none | From v0.6.0. The loop's [request folder](native-lanes.md#the-request-folder-of-a-codex-loop) is added to new sessions without being listed here. Up to 16 absolute folders, passed on every turn as `-c sandbox_workspace_write.writable_roots=[...]`. Needs `sandbox: workspace-write`. A `-c` value may replace a list kept in Codex's own `config.toml`. Not given to a native lane started on this route. |
| `network_access` | `false` | From v0.6.0. `true` passes `-c sandbox_workspace_write.network_access=true` on every turn. Needs `sandbox: workspace-write`. Not given to a native lane started on this route. |
| `extra_args` | none | Appended as is. See [declared effort](#declared-codex-effort). |
| `env` | none | Environment overrides for fresh and resumed turns, inherited by probes. For separate accounts, set `CLAUDE_CONFIG_DIR` (Claude) or `CODEX_HOME` (Codex). Values are literal; use absolute paths. |

**Going back to an older build.** A build from before `writable_roots` and `network_access` refuses a whole configuration with either key in `codex`, and a referenced fallbacks file with either key in a candidate, because unknown keys are refused. Remove both keys before running an older binary. Such a build also refuses `loop.lanes_own_folders_only`, so remove that too. Once those keys are removed, a Claude Code lane on an older build gets the route's `--add-dir` folders again, and the coordinator's wildcard handoff rules again let it edit any lane's handoff and report.

Environment overrides inherit the rest of the supervisor's environment. They do not change the supervisor's login or environment. Codex's structured rate-limit check uses the same overrides as its turn. `probe.env` overrides inherited values for probes only, including their rate-limit checks. See the [three-account example](fallbacks.md#multiple-subscriptions).

A running headless turn cannot be steered or queued into. A nudge to a stalled headless turn is recorded as a warning instead. The attempt still counts toward `max_nudges` and `min_wake_interval`, so a headless turn that stays stalled reaches the awaiting-user hold after `max_nudges` warnings.

### Declared Codex effort

`init --role coordinator --agent codex --effort high` writes `extra_args: [-c, 'model_reasoning_effort="high"']`. The [model policy](#model_policy) and the owner's effort ceiling use that choice on the first route and on any Codex route that inherits it. With a ceiling of `medium`, `validate` refuses this configuration and `doctor` warns. The model policy still needs a stated model to compare the route.

Looptender reads a single top-level `model_reasoning_effort` in a list of configuration overrides (`-c key=value`, `--config key=value`, `-ckey=value` or `--config=key=value`). The level can be bare, single-quoted or double-quoted. Codex coordinator setup accepts `minimal`, `low`, `medium`, `high` and `xhigh` with `--effort`. When reading `extra_args`, Looptender also recognizes `max`, `ultra` and `persistent` for policy and ceiling checks.

`max` is the highest level on the ceiling scale. It passes a ceiling of `max` and exceeds any lower ceiling. Both `ultra` and `persistent` are off the scale, so with any ceiling set, `validate` refuses the configuration and `doctor` warns. Without a ceiling there is no ceiling check.

Omitted, unrecognized, repeated or malformed declarations, profile settings and argument lists with other flags or positional arguments leave effort unstated. Looptender does not read Codex profiles or infer a default. The arguments passed to Codex stay unchanged.

A route from the [standard list](routes.md) that sets its own `effort` uses that instead, for its turns and for these checks: the loop's `model_reasoning_effort` is taken out of the arguments the route inherits.

<a id="cursor"></a>

## cursor

The Grok Build CLI adapter is in v0.2.0, not v0.1.5. It accepts `transport` (`print`, the default, or `acp`), `cli` (default `agent`, or `grok` with `transport: acp`), required `workdir`, optional `model`, optional `env`, and optional `fresh_start_versions` (print transport only): up to 16 further CLI versions, written as the CLI prints them (`2030.01.02-abcdef0`; for the Grok binary its version and build, `grok 1.2.3 (0123456789ab)`, without the channel in square brackets), for which you have confirmed that it writes its first stream records before submitting a prompt. That list only widens [when a new conversation may follow a turn that failed before starting](cursor.md#turns-identity-and-controls); leave it out unless you have checked. There is no `extra_args` or automatic approval flag. `authenticate` (`acp` transport only) is still accepted and [has no effect](cursor.md#the-acp-transport): only a person starts a sign-in. Use guided `init --agent cursor` or write the YAML directly.

Fallbacks and switch-back depend on the transport:

- **`print`:** the loop runs alone. A route list, an enabled `switch_back` and a print-mode Grok Build fallback candidate are refused, because print mode reports no structured error classes or reset times and every failure stays `unknown`. `init --agent cursor` writes this transport when `agent` is on `PATH`.
- **`acp`:** the loop may have `fallbacks` and `switch_back`, and Grok Build may be a fallback candidate, added with [`fallbacks add`](fallbacks.md#add-a-fallback-with-guided-setup) or written by hand ([candidates](fallbacks.md#candidates)). A refusal is classified, and so is a rate limit that carries a structured sign of one. `init --agent cursor --grok-transport acp` writes this transport. Experimental: tested only with stand-in agents. See [the ACP transport](cursor.md#the-acp-transport).

See [Grok Build supervision](cursor.md) for stdin transport, exact identity, output bounds, permission behavior and unverified live acceptance.

## Antigravity permission mode

On an `adapter: antigravity` route you can add `mode` under `antigravity` in the loop or its fallback file (unreleased). Only `default`, `accept-edits` and `plan` are accepted. `accept-edits` covers file edits only. Commands still ask unless your own rules allow them. Omit the key to leave your own `agy` settings alone. If Looptender confirmed a non-default mode in this conversation, removing the key stops the turn before any prompt. Set `default` and wait for confirmation first, or remove the saved session. See [permission mode](antigravity.md#permission-mode) for resume checks and failures.

<a id="generic-acp-agent"></a>

## Generic ACP agent

From v0.6.0; **fixture-tested with stand-in agents only, no live third-party ACP agent has been verified end to end**. `adapter: acp` supervises any stdio Agent Client Protocol (ACP) agent through Looptender's detached ACP worker, without bespoke per-agent transport glue.

```yaml
version: 1
loop:
  name: example-acp-loop
  state_dir: state
  prompt: Continue the example task.
  adapter: acp
  acp:
    command:
      - example-acp-agent
      - --stdio
    workdir: /example/project
    env:
      EXAMPLE_PROFILE: local
```

| Field | Required | Meaning |
| --- | --- | --- |
| `command` | yes | Non-empty argv list whose first element is an explicit executable name or path. Looptender runs it directly with no shell wrapper and refuses empty arguments or control characters. |
| `workdir` | yes | Working directory where the agent runs. Relative paths resolve against the configuration file. |
| `env` | no | Extra environment variables for the agent process. Key-shaped secret variable names are refused. |
| `model` | no | Unreleased; fixture-tested only. The model this route runs on: one of the values the agent offers for its model session option. See [Model and effort](#generic-acp-model-and-effort). Unset leaves the agent's own choice alone. |
| `effort` | no | Unreleased; fixture-tested only. The same for the agent's thought level option. |

`adapter: acp` supports `fallbacks`, `routes`, `switch_back`, and `adapter: acp` fallback candidates using the model-free `acp` probe (`probe.kind` defaults to `acp` and is required when fallbacks, routes, or switch-back are configured). `loop.switch_at` and `loop.timing` are not supported for `acp` loops.

### Model and effort

<a id="generic-acp-model-and-effort"></a>

**Model and effort.** With `acp.model` or `acp.effort` set, Looptender sets that value through ACP each time it opens the session (`session/new`, `session/resume` and `session/load`), because an agent need not keep a value across a reopen:

- It reads the `configOptions` the agent returns when the session opens and finds the option by ACP category, `model` or `thought_level`. Only when no option has that category does it take the option whose `id` is `model` or `thought_level`, and only if that option names no other category.
- When the option's current value differs, it sends `session/set_config_option` and checks that the agent's answer shows the configured value. It sends nothing when the value is already set.
- The turn fails as `unknown`, and **no prompt is sent**, when the agent returns no such option, does not list the configured value, refuses the change, or answers with another value. A `session/load` answered with `null` carries no options, so it fails the same way. When the agent returns no such option or does not list the configured value, the error evidence reads `source=acp, code=option_unavailable`: compare `acp.model` and `acp.effort` with the values the agent offers. The evidence does not say which of the two it was. A malformed option list, a refused change and an answer with another value have no code of their own. The code is a diagnostic only: the class stays `unknown`, which never moves a loop.
- A `config_option_update` during the turn that shows another model fails the turn.
- Nothing else can be set. There is no key for an agent's `mode` or for any other option, and Looptender never sends `session/set_config_option` for one: a mode is often a permission setting, and that stays the person's own configuration of the agent.

With neither key, Looptender reads no option and sends no `session/set_config_option`, as before. `init --agent acp --model <value>` writes `acp.model`; effort is set in the file. An ACP route that names them states its model and effort like any other route: `status` and `routes` show them, and [`model_policy`](#model_policy) and the owner's effort ceiling compare them. An ACP route with neither key is still reported as not compared. The shared route list (`routes add`) takes Claude Code and Codex routes only, so it has no ACP form. Which categories and ids released ACP agents use for model and effort has not been checked against a real agent; the behaviour follows the ACP specification and is tested with stand-in agents only. The decision is recorded in the design note in [#1618](https://github.com/looptender/looptender/pull/1618).

### Setup and diagnostics

Setup and diagnostics:

- `looptender init --agent acp` creates an `adapter: acp` configuration with pinned `acp.command` argv and `acp.workdir`, either from explicit `--acp-command` (plus repeatable `--acp-arg`) or from a local `agent.json` / `registry.json` manifest via `--acp-registry <file> --acp-agent <id>`. Repeatable `--fallback` adds the Claude Code or Codex fallbacks you name; see [Generic ACP setup](setup.md#acp-setup).
- Local registry selection reads only the local file (zero background network fetches) and resolves `distribution.binary` for the current platform only when the executable is already installed locally. Uninstalled binary archives and `npx` / `uvx` auto-installers are refused cleanly; Looptender never downloads or auto-installs ACP agents or packages.
- `looptender doctor` checks that `acp.command[0]` resolves to an executable and that `acp.workdir` exists and is a directory, then asks the agent what it advertises with one `initialize` request; see [the ACP capability check](diagnostics.md#acp-capability-check). For claude-agent-acp and codex-acp it also compares the version the agent reports with the minimum, 0.117.1 and 2.14.0. It opens no session, sends no prompt and never displays environment variable values. With `--offline`, or from a session that carries a BB thread or supervisor marker, the agent is not started.

### Protocol rules

Verified against stand-in fixtures. The rules are in alphabetical order.

#### Custom requests

**Custom requests Looptender does not know:** ACP reserves method names that start with `_` for extensions. A request (a message with an `id`) for such a method is answered with the JSON-RPC error `-32601` (method not found), as ACP asks, and the turn goes on. The answer carries only the request's `id`, the code and the words "Method not found"; the request's parameters are never read, stored or logged. At most 16 are answered in a turn, and one more fails the turn as `unknown`. A custom notification (no `id`) is ignored as above and answered with nothing. Every other request Looptender does not know, including `fs/` and `terminal/` methods it never advertises, still fails the turn. A permission request is never answered this way: it holds for a person as below. The same rule applies to Antigravity and to Grok Build over ACP, which share the gate; a request in Grok Build's own `_x.ai/` namespace is the exception and [still fails the turn](cursor.md).

#### Errors: auth, refusals and unclassified

**Auth (`-32000`), refusals (`stopReason: "refusal"`), and unclassified errors:** `-32000` classifies as `auth`; `stopReason: "refusal"` classifies as `refused` (distinct from limits); `-32603` and non-JSON noise stay `unknown`.

#### History replayed by `session/load`

**History replayed by `session/load`:** the agent sends the earlier conversation again as `session/update` messages before it answers. Looptender checks each one's shape and session, then drops it: the content is never read, stored or logged, and nothing is decided from it. There is no count limit on these messages; each must fit the 1 MiB frame limit and the whole replay must finish within the setup time limit (two minutes), or the turn fails as `unknown` and no prompt is sent. A replayed message for another session, or a permission request before the prompt, fails the turn the same way. A `null` result is accepted for `session/load` only.

#### Notifications

**Notifications Looptender does not handle:** a message with a method and no `id` that Looptender does not handle, such as `auth/status_update` or an agent's own `_`-prefixed notification, is ignored at any point in the turn, as ACP asks. Each must fit the 1 MiB frame limit. Before the prompt is sent, at most 256 are accepted and one more fails the turn as `unknown`; while the agent works on the prompt there is no count limit, as for `session/update`. Their content is never read or logged, so no sign-in state, limit or handoff comes from them. A request (with an `id`) Looptender does not handle, a malformed message, a `session/update` for another session, and a `quota/status_update` from an agent that did not advertise `quota` still fail the turn as `unknown`.

#### Permission prompts and owned stop

**Permission prompts and owned stop:** `session/request_permission` cancels the turn and saves a durable `DeferredInteraction` hold across restarts until adopted; `stop` sends `session/cancel` when a prompt is in flight, waits at most two seconds for the agent to exit, then terminates only Looptender's owned worker process group, whether or not the agent answered ([details](antigravity.md#detached-runner)).

#### Questions sent as a form

**Questions sent as a form:** `initialize` declares `clientCapabilities.elicitation: {"form": {}}` (URL mode is not declared). An `elicitation/create` request with an `id`, `mode: "form"` and the turn's own `sessionId`, received while the prompt is in flight, is treated exactly like a permission request: the hold is saved first, `session/cancel` is sent once, and the request is answered `{"action": "cancel"}`. Looptender never answers `accept` or `decline`, never supplies content, and does not read, store or log the question's `message`, `requestedSchema` or `toolCallId`. Any other question (URL mode or another mode, a `requestId` with no session, another session, outside the prompt, a repeated `id`, or more than 64 permission requests and questions in a turn) ends the turn as `unknown`. The rules are those of [the Antigravity profile](antigravity.md#a-question-sent-as-a-form), whose code this shares. **This changes what a loop does:** an agent that asked in its message text may now send a form instead, and the loop then holds for a person where it used to wake the agent again. A person sees it as the same hold a permission request raises: `looptender status` shows the loop waiting for a person, and nothing is sent to that target while it holds. The cancelled question is not kept and cannot be answered through Looptender: open the session in the agent's own tool, answer or redirect it there, then run `looptender resume`. There is no setting that turns this off. An agent that asks only in message text still ends the turn normally. Fixture-tested only; no real agent has been seen sending a form.

#### Quota limits

**Quota limits (`-32003`):** classified as `rate_limit` (reading a future RFC 3339 `data.resetsAt` at most 35 days ahead) only when `initialize` advertised `agentCapabilities.quota`; an unadvertised `-32003` stays `unknown`.

#### Session resume

**Session resume:** turn 1 opens with `session/new` and saves `sessionId`; later turns reopen that session. When `initialize` advertised `agentCapabilities.sessionCapabilities.resume`, Looptender sends `session/resume`. When it advertised only `agentCapabilities.loadSession: true`, Looptender sends `session/load` with the same `sessionId`, `cwd` and an empty `mcpServers` list. If either answers `-32002` (session discarded/not found), Looptender reports `SessionLost` and holds for a person; it never falls back to `session/new`. A person starts a new session on purpose with [`looptender session reset`](operations.md#resetting-an-antigravity-target) (unreleased), then `looptender resume`: the next turn opens with `session/new`. With `loop.prompt_goal_on_change`, the saved `sessionId` (hashed) is what [ties a full goal copy to a conversation](goals.md#sending-an-unchanged-goal-once): a send with no saved session carries the goal in full. An agent that advertises neither cannot continue a conversation, so its turn fails as `unknown` after `initialize`, before any session is opened. The error evidence then reads `source=acp, code=no_session_capability`; an agent that answers `initialize` with a protocol version other than 1 fails the same way with `code=unsupported_protocol_version`. Both are diagnostics only: the class stays `unknown`, which never moves a loop.

#### Unconfirmed turn start

**A turn whose start is unconfirmed:** if a crash leaves a turn recorded with no confirmed worker, checks and sends on that target fail closed. A person clears it with `looptender session clear-unconfirmed`, the [same command and rules as for an Antigravity target](antigravity.md#detached-runner): it is refused from a supervised session, keeps the saved session and every hold, and sends nothing.

#### Unknown `session/update` kinds

**`session/update` kinds Looptender does not know:** a `session/update` for the turn's session whose `sessionUpdate` kind is not one Looptender knows, such as a kind a newer agent adds, is counted and dropped. Its content is never read, stored or logged, and nothing is decided from it, so it cannot become a permission hold, a limit or a sign-in state. Only the kind's name is kept, so a person can see that the agent sent one: up to 16 distinct names per turn, each at most 32 characters of ASCII letters, digits, `_`, `-` and `.`, go to the loop's [unrecognized-shapes record](diagnostics.md#private-diagnostic-sidecars-and-privacy-bounds) as `acp` / `enum_value` / `session_update:<kind>` and appear in `looptender status`. A kind whose name does not fit that, or a seventeenth distinct kind, is recorded only as `session_update_unnamed`. The kind must be a non-blank string of at most 256 bytes with no control characters. A turn accepts at most 16,384 such updates; one more fails the turn as `unknown`. Before the prompt is sent they also count toward the 256 `session/update` messages accepted during setup (a `session/load` replay has no setup count, only the 16,384). A missing or malformed kind, an update for another session, and a `session/update` sent as a request still fail the turn as `unknown`. The same rule applies to [Antigravity](antigravity.md) and to [Grok Build over ACP](cursor.md#the-acp-transport), which share this gate.

### Checked against real programs

<a id="sessionpipe-observed"></a>

<a id="generic-acp-real-programs"></a>

**Checked against a real program, without a sign-in.** On 2026-12-30 Looptender's generic ACP runner and its `acp` probe were run once each against Gemini CLI 0.70.0 started as `gemini --acp` on macOS, in an empty scratch home directory with the network denied: no sign-in, no key, and no prompt was sent. This is not an end-to-end check.

| Step | The program answered | Looptender |
| --- | --- | --- |
| `initialize` | protocol version 1; `loadSession: true`; no `sessionCapabilities.resume`, no `quota`, no `auth`; `agentInfo` `gemini-cli` 0.70.0 | Accepted as an agent that reopens sessions with `session/load`. |
| `session/new`, not signed in | `-32000` | The turn failed as `auth` (`source=acp, code=unauthenticated`), and no `session/prompt` was sent. |
| `acp` probe | the same `initialize` answer | `unknown`, "quota capability not advertised": it can be a first route, but not a fallback candidate or a switch-back target. |

One difference from the fixtures: asked by hand to `session/load` a session it does not have, that version answered `-32603` (internal error), not `-32002`. Looptender reads only the code, so a saved session that Gemini CLI has discarded would show as an `unknown` error, re-prompted up to `errors.max_reprompts` before a person is asked, instead of `SessionLost`. Looptender does not read the error's text to tell the two apart. The answer was the same signed in, checked only on 0.70.0 on macOS, and the same without a sign-in on 0.74.1 and a 0.76.0 nightly on macOS, Ubuntu 26.04 and Windows 11; it is reported upstream as [google-gemini/gemini-cli issue 31186](https://github.com/google-gemini/gemini-cli/issues/31186). Looptender adds no workaround for it.

The same check was run on 2026-12-30 against a second program, Grok Build 1.0.116 started as `grok agent --no-leader stdio`, configured as `adapter: acp` and not through [Grok Build's own route](cursor.md): an empty scratch home, the network denied, no sign-in, no key, and no prompt sent.

| Step | The program answered | Looptender |
| --- | --- | --- |
| `initialize` | protocol version 1; `loadSession: true`; `sessionCapabilities` with `resume`, `list` and `close`; `auth: {}` with no `status`; no `quota`; no `agentInfo` | Accepted as an agent that reopens sessions with `session/resume`. |
| notifications before the session | several `_x.ai/session/setup` and `_x.ai/mcp/servers_updated` | Ignored, as custom notifications are. |
| `session/new`, not signed in | `-32000` | The turn failed as `auth` (`source=acp, code=unauthenticated`), and no `session/prompt` was sent. |
| `acp` probe | the same `initialize` answer; `-32601` to `auth/status` | The probe sent `auth/status`, ignored the `-32601`, and reported `unknown`, "quota capability not advertised": it can be a first route, but not a fallback candidate or a switch-back target. |

That program advertises an `auth` capability without `auth.status` and answers `auth/status` with `-32601`, which ACP allows: a client may call `auth/status` only when `agentCapabilities.auth.status` is advertised. The probe sent it because it then treated any `auth` capability as that one; that was Looptender's defect, and the probe now asks only when `auth.status` is advertised.

Not checked with any real program: a signed-in turn, the replay after `session/load`, permission requests, config options and limits.

## sessionpipe (observed, v0.3.0)

An observed target: one agent session that [sessionpipe](sessionpipe.md#observed-sessions) reports, read from a tier-0 file sink. By default looptender does not send to, wake, re-prompt or stop it; the `send` field below turns on the [wake options](sessionpipe.md#waking-an-observed-session-opt-in).

| Field | Required | Meaning |
| --- | --- | --- |
| `session` | yes | The session as sessionpipe names it, `<harness>:<id>`, for example `claude-code:8c132906-8c3f-4814-870a-afc3d05e1d2e`. |
| `events_file` | yes | The file given to `sessionpipe sink add file:PATH --tier 0`. A relative path resolves against the configuration file; give sessionpipe the same absolute path. |
| `limits_file` | no | Opt-in: the file given to a second sink, `sessionpipe sink add file:PATH --tier 1`, kept separate from `events_file`. Looptender matches turns using event metadata and the turn end reason. It reads the session's usage windows and the error class of a failed turn. See [limits from a tier-1 file](sessionpipe.md#limits-from-a-tier-1-file-opt-in). It must be a different file from `events_file`, and on Unix private to your account. Absent, the default, reads no limit. |
| `stale_after` | no | How long the session may say nothing before its state reads unknown (default `10m`, between `2m` and `168h`). Silence is never idle. |
| `closed_hold_after` | no | Unreleased. How long the chat may [stay closed](sessionpipe.md#a-closed-chat-waits) before the loop holds for a person with one notice (default `24h`, between `1h` and `720h`). The time runs by the clock from the closing event and includes time the computer slept, so a laptop shut over a weekend with the chat closed finds the loop held; a resume starts it again. An earlier build refuses a configuration that sets it. |
| `cli` | no | The `sessionpipe` command, default `sessionpipe`. `doctor` runs it (`--version`, `status --json`, and with `send` also `ask status`), and a wake runs `ask`. Observing never does. |
| `send` | no | `wake_only` opts in to [waking the session when it is idle](sessionpipe.md#waking-an-observed-session-opt-in), through `sessionpipe ask`, with the loop's prompt. With `limits_file`, [one wake can follow a known reset](sessionpipe.md#one-wake-after-a-limit-resets). Absent, the default, never sends. From v0.7.0 `init --wake-when-idle` [writes it after a review](sessionpipe.md#turning-wakes-on-at-setup). |
| `children` | no | From v0.7.0. `observed` opts in to [counting the sessions that name this one](sessionpipe.md#observed-children) as `parent_id` or `delegated_by` in the same file as child work. Read-only: nothing is adopted, sent or created. Absent, the default, reads no other session. |

Without `send`, the loop must have no `prompt` or `prompt_file`; with `send: wake_only` it needs one. Either way it may have no `fallbacks` or `routes`, no `switch_back` and no `timing`, and a sessionpipe target cannot be a fallback candidate.

## An agent defined in configuration

v0.2.0 (roadmap K2); **fixture-tested with stand-in agents only, no real agent has been run from a definition**. `adapter: custom` describes an agent looptender has no built-in runner for, from its documented command-line interface. It runs one turn per process through the same runner as headless Claude Code and Codex: a detached turn, a private prompt file, per-target session storage and the owned stop.

Three rules hold for every definition:

- **No shell.** Every command is an argv list. A setting's value is always exactly one argument.
- **The prompt is never an argument.** It is passed on standard input, or in a private file the command is pointed at.
- **No text is matched.** A JSON field is compared for equality with codes you declare. A value that is not shaped like a code (letters, digits, `_ . : -`, at most 64) is treated as absent. Anything you do not declare is `unknown` to keepgoing.

```yaml
loop:
  adapter: custom
  custom:
    name: example-agent              # label; the provider when none is set
    workdir: /example/project
    env: {EXAMPLE_HOME: /example/account-a}
    values: {model: example-model}   # this loop's values for the settings
    definition:
      settings: [model]              # names the commands may use as {name}
      start: [example-agent, run, --json, [--model, "{model}"]]
      resume: [example-agent, run, --json, [--model, "{model}"], --session, "{session}"]
      prompt: stdin                  # or file, with {prompt_file} in the commands
      output:
        format: jsonl                # or json: one object
        max_bytes: 1048576
        select: {field: type, equals: result}
      session: {field: session}      # or {file: .example/session}
      finished: {exit_codes: [0], field: status, equals: [ok]}
      waiting: {exit_codes: [2], field: status, equals: [needs_input]}
      errors:
        field: error.code
        classes: {quota_exceeded: rate_limit, unauthorized: auth}
        http_status_field: error.status
        exit_codes: {75: network}
      probe:
        argv: [example-agent, check, --json, [--model, "{model}"]]
      limits:
        argv: [example-agent, limits, --json]
        blocked: {field: blocked, equals: ["true"]}
        resets_at_field: resets_at
      capabilities: {exact_resume: true, can_be_stopped: true, structured_errors: true, structured_waiting: true}
```

| Key | Meaning |
| --- | --- |
| `name`, `workdir`, `env` | A label (lower-case letters, digits, hyphens), where turns run, and extra environment for turns, the probe and the limit lookup. |
| `values` | Values for the definition's `settings`. One line each. |
| `settings` | The names the commands may refer to as `{name}`. `model` is also what `status` and probes call the model. |
| `start`, `resume` | Argv. The first argument is the executable, written out: a bare name such as `example-agent` is looked up on `PATH`, and a path such as `./bin/example-agent` resolves against the directory of the configuration file, like every other command in a configuration (not against `workdir`). A shell given a command string (`sh -c …`, `cmd /c …`, `powershell -Command …`) is refused. That is a guard against an obvious mistake, not a security boundary: a wrapper script, `env sh -c` or another interpreter is not detected, and what a command does is yours to know. An item is one argument, or a list of arguments left out together when a setting they refer to has no value. `resume` is used when a session is saved and may refer to `{session}`. |
| `prompt` | `stdin` (default) or `file`. With `file` the commands must refer to `{prompt_file}`, the private file holding the prompt, and standard input is empty. |
| `output` | `format` is `json` (one object) or `jsonl` (one object per line; lines that are not objects are skipped). `max_bytes` (default 1 MiB, 1 KiB to 16 MiB) bounds what is read. A turn that printed more is not read at all, whatever the part that fits says: it is a failed turn of `unknown` class, no session is taken from it, and the ordinary re-prompts follow (up to `errors.max_reprompts`, then a hold). Nothing needs removing by hand; the next turn replaces the output. `select` picks the object every rule reads: the last one whose field has that value, or the last object without it. |
| `session` | Where the session identity comes from: a `field` of the output (with its own optional `select`), or a `file` under the working directory (one token, at most 256 bytes, a regular file). An identity must be a token that does not begin with a hyphen; anything else is not saved. |
| `finished` | The turn ended healthy: the exit code is one of `exit_codes` **and** `field` has one of `equals`, when a field is given. `exit_codes` defaults to `[0]`, also when a field is given: a field alone never makes a killed turn (exit 137) or one with an unreadable exit record healthy. |
| `waiting` | The turn ended waiting on a person, with the same form and the same `exit_codes` default. It is read before `finished`, so a turn both rules match is a wait; a waiting rule that would leave `finished` nothing to match is refused. It raises one awaiting-user hold and one report; nothing is approved or answered. See [after a wait](#after-a-turn-that-waited-on-a-person). |
| `errors` | Classifies a failed turn. `classes` maps the agent's codes in `field` to `rate_limit`, `auth`, `restricted`, `refused`, `overloaded`, `network` or `unknown`; `http_status_field` is read as an HTTP status; `exit_codes` maps failing exit codes. Anything unmatched is `unknown`. A `restricted` or `refused` result in any of the three outranks what the others say. |
| `probe` | A real request that lets the agent be a [fallback](fallbacks.md): it receives the fixed probe prompt the way turns receive theirs, uses the probe's model for `{model}`, and is judged by `finished` and `errors`. Its output is bounded as it is read. **looptender cannot tell what your probe command does.** If it is the agent's ordinary turn command, every probe is a full paid turn with the agent's tools and side effects. A hand-written fallbacks file, the only kind a defined agent gets, probes each fallback every 4 hours by default, up to 6 times a day (`probe.every`, `probe.daily_cap`), and once more before each handoff: **up to six full paid turns a day per fallback, plus one per handoff, while the loop runs**. Use the agent's cheapest documented check, or raise `probe.every` and lower `probe.daily_cap`. `fallbacks check --dry-run` and `doctor` say this too. Without a probe a candidate needs a `command` probe. |
| `limits` | One command printing one JSON object, run only when a failed turn or probe is unclassified, in the same environment. `blocked` (a field and its values) says the account is blocked by a usage limit; `resets_at_field` is an RFC 3339 time or Unix seconds. |
| `capabilities` | `exact_resume`, `can_be_stopped`, `structured_errors`, `structured_waiting`. |

**Capabilities must be observable.** Validation refuses a capability with no rule behind it, and a rule without its capability, so a definition cannot claim more than looptender can check or carry rules that are silently ignored:

- `exact_resume` needs `session` and a `resume` command that refers to `{session}`. Without it every turn starts a new session.
- `structured_errors` needs `errors`. Without it every failure is `unknown`.
- `structured_waiting` needs `waiting`.
- `can_be_stopped` needs nothing: the turn runs under looptender's own wrapper. Without it `stop` holds the loop but does not signal a running turn.
- `retries_itself`, `fails_over_itself`, `schedules_itself` and `child_work` are refused for now: a definition has no way to let looptender observe them.

### What moves work to a fallback

Your mapping decides it. A code, HTTP status or exit code that you map to a class in the loop's `errors.failover_on` (by default `rate_limit`) **moves work to a fallback**, and so does a `limits` lookup that reports the account blocked.

**Map only a real provider limit to such a class.** A refusal, a policy block or an account restriction is not a limit. Map the agent's code for one to `refused` (the model or provider declined the turn) or `restricted` (the provider denied permission): a restricted turn holds for a person at once and a `resume` asks for one more try, and a refused turn is continued in the same session with growing spacing until `refusal.ask_after` asks a person; neither ever moves ([operations](operations.md#a-refused-or-restricted-turn)). A declared refusal or restriction also wins over a matching `finished` rule, so a turn the agent reports as finished but declined is not counted as done. Left unmapped it is `unknown`, which never moves work either: the loop re-prompts within its bounds and then holds. Validation refuses a definition that maps a code looptender itself reads as a restriction or a refusal (`refusal`, `refused`, `policy`, `permission_denied`, `permission_error`, `forbidden`, `restricted`, `oauth_org_not_allowed`, `account_on_hold`, `billing_error`, `cyberPolicy`, `misalignmentPolicyViolation`, `403`) to `rate_limit`, `auth`, `overloaded` or `network`. looptender is never a way around a provider's safeguards, and it cannot check that a code you mapped really means a limit, so it says every such mapping in words instead:

```text
failover (primary, defined agent example-agent): exit code 75 is treated as a network failure and will move work to a fallback
failover (primary, defined agent example-agent): a result whose error.code is "quota_exceeded" is treated as a rate limit and will move work to a fallback
```

`keepgoing validate` prints one such line per mapping, for the primary and for each defined fallback, and `doctor` reports them as `agent.<target>.failover` with a warning. Read them when you write a definition. Note that `http_status_field` uses looptender's own table: 429 is a rate limit, 401 an authentication failure, 403 a restriction, 503 and 529 an overloaded provider. A 429 beside a code that neither `classes` nor looptender knows is `unknown` instead, because some providers also send 429 for a spent budget ([more](fallbacks.md#what-counts-as-a-usage-limit)). A 403 therefore never moves work, whatever `failover_on` lists.

### After a turn that waited on a person

The hold's note is the fixed text looptender uses for any interaction it cannot answer. Deal with what the agent asked for in the agent itself, then run `keepgoing resume`. What happens next is not a continuation of the answer you gave: the waiting turn's output is still the latest turn, and a turn that matched `waiting` is never read as finished, even if it also matches `finished`. With the wait set aside it is a failed turn of `unknown` class, so the next check **sends the loop's task prompt again into the same session** as a re-prompt, which counts toward `errors.max_reprompts`. A later turn that ends waiting raises a new hold.

### Saved session

A saved session identity is checked again each time it is read. A value that is not a token (for example after the file was edited or damaged) is never passed to the agent. If the last turn reported its session, that is saved again and used. Otherwise looptender cannot name the conversation to continue, and it does not start a new one in its place, because that would lose the agent's context without anyone deciding to: the loop is held for a person, and the hold's reason names the way out. Run [`looptender session reset`](operations.md#starting-a-new-conversation-on-purpose) to start a new conversation on purpose, then `looptender resume`. No file needs editing.

`keepgoing doctor` checks that the working directory exists, resolves the executable of every command the definition names (start, resume, probe, limits) without running any, and lists what the definition lets looptender do and what it cannot (`agent.<target>.capabilities` and `agent.<target>.limits`). It queries no version, login or account for a defined agent. The [capability matrix](adapters.md) has a column for defined agents. Guided `init` and `fallbacks add` do not create one; write the entry by hand. The saved session identifier is used to resume but is not shown by `status` or `keepgoing runs`.

## progress

| Field | Default | Meaning |
| --- | --- | --- |
| `repositories` | none | Repositories whose worktrees are fingerprinted. Without this, stall detection is off and an active session is left alone. |
| `lanes` | `false` | Since v0.5.0, opt-in, fixture-tested only. For a [coordinator](coordinating-lanes.md), whose lanes do the work: a lane starting or finishing a turn may extend `loop.limits.no_progress_timeout` when it is reached, a bounded number of times without Git progress (`lane_extensions`). A lane starts when a direct lane the adapter lists (BB) appears already working; it finishes a turn when it goes from working to idle; a [Looptender lane](native-lanes.md) counts when it is started or settles without error, at its own times. A lane in error, a lane that is only working, an unarchived lane, and anything in a transcript never count. Acts only with `no_progress_timeout`; stall nudges and the hung-turn rule still count from the last Git progress. Not written by setup unless asked (`init --lane-progress`); a successor set up with `--succeeds` carries the continued loop's setting. See [lane progress](design/lane-progress.md). A binary from before this key refuses a configuration that sets it. |
| `lane_extensions` | `3` | Since v0.5.0. With `lanes`, how many times lane activity may extend the no-progress timeout before Git progresses again in `repositories` (a fingerprint change between two checks of the same list; a list edit alone renews nothing); `0` means the default, at most `20`. When they are spent the loop holds as without `lanes`. Requires `lanes`. A binary from before this key refuses a configuration that sets it. |
| `lane_slots` | none | From v0.6.0, opt-in, fixture-tested only. For a [coordinator](coordinating-lanes.md): how many lanes it is expected to keep busy, 2 to 50. An idle coordinator with fewer lanes working gets one [free lane slots notice](operations.md#free-lane-slots) per change in its working lanes. With none working for 30 minutes, its ordinary wakes carry the [no-lanes-running line](operations.md#no-lanes-running) (not in v0.6.0). Left out or `0`, neither is sent. It is not a cap and starts nothing. A binary from before this key refuses a configuration that sets it. |
| `unread_worktree_checks` | `3` | Since v0.5.0. With `loop.limits.no_progress_timeout`, how many checks in a row a worktree Git could not read may defer a no-progress hold before it is treated as unchanged; holds are also deferred at most this number less one times since Git last moved; a lane extension does not renew them, so with `lanes` a loop holds within `(lane_extensions + 1)` timeouts plus this number less one check intervals. `1` never defers; `0` means the default, at most `20`. An unread worktree never counts as progress. See [worktrees Git could not read](design/unread-worktrees.md). A binary from before this key refuses a configuration that sets it. |
| `stall_after` | `30m` | How long the fingerprint may stay unchanged while the session is active before a nudge. |
| `max_nudges` | `3` | Nudge attempts a stalled session gets, delivered or not, before the loop is marked awaiting user and reports `await_user`. From v0.6.0, [nudges skipped for queued input](operations.md#bounds-on-repeated-work) also count. Git progress or a nonactive observation resets the count. |
| `stop_hung_turn` | `false` | Fixture-tested only, BB threads that track Git. Stops a turn that shows every sign of [having hung through an outage](operations.md#stopping-a-hung-turn-once-opt-in) once, in place of the first nudge held back for it, so the ordinary rules recover it when it has ended. A turn is never stopped twice. A build from before this key refuses a configuration that sets it. |
| `min_wake_interval` | `60m` | Minimum gap between a nudge and anything sent before it: a wake, nudge, re-prompt, or handoff. From v0.6.0, skipping a nudge for queued input also starts this interval. |
| `flag_after_sends` | `6` | Messages sent with no recorded change to the repositories that raise the [no-progress flag](dock.md#the-no-progress-flag): wakes, nudges, re-prompts, notices about failed lanes, and briefs sent on a move to another route or back, each by the send's own result, and turn retries the provider accepted. `0` turns this fact off. A whole number from 0 to 1000. The flag only informs: it never holds, pauses, moves or stops anything. A binary from before this key refuses a configuration that sets it. |
| `flag_after_errors` | `4` | Checks that found an error or retried the turn, with no recorded change to the repositories, that raise the same flag; `0` turns this fact off. A whole number from 0 to 1000. A binary from before this key refuses a configuration that sets it. |
| `idle_spacing` | off | Off when absent. Spaces idle wakes after which nothing changed that looptender can see: `{first: 10m, max: 2h}`, with `idle_spacing: {}` taking those defaults. Since v0.4.0: [a new setup writes it](setup.md#scripted-setup) as `{first: 10m, max: 50m}` unless declined; existing configurations are not changed. Its own opt-in `hold_after: N` (off by default, v0.4.0) holds for a person in place of the wake that would follow N unchanged ones. See [spacing idle wakes that changed nothing](#spacing-idle-wakes-that-changed-nothing). In v0.3.0 (`first` and `max`); a build from before v0.3.0 refuses a configuration that sets it. |
| `prompt_cache_lifetime` | `1h` | v0.4.0. How long the provider is taken to keep the conversation's prompt cache after a turn, `1m` to `24h`. It is used only to label idle wakes warm or cold in `status`; it changes no wake. The default is an assumption, not a provider guarantee: see [idle wakes and the prompt cache](#idle-wakes-and-the-prompt-cache). A build from before this key refuses a configuration that sets it. |

The fingerprint covers every worktree of each repository. It includes `HEAD`, `git status --porcelain` for tracked files, and the size and modification time of tracked files that differ from `HEAD`. Untracked files and transcripts are never read. The working files are compared through a short-lived private Git folder of Looptender's own, in `git-reads` in its per-user state directory, with a copy of the index, of the ignore and attribute patterns (`info/exclude`, `info/attributes`, and the files `core.excludesFile` and `core.attributesFile` name or their defaults; anything but a regular file of at most 100 MB is skipped), and only plain settings such as line endings, and whether the checkout is sparse, copied from yours. So a repository's hooks, file-system monitor and content filters are not used, nothing is fetched, and nothing is written in the repository or its Git folder. The folder is removed after each read; one left by a killed process is removed by the first later read that starts at least a minute after it was last written to, and never while another read uses it. When Git had to compare touched files again, the refreshed copy of the index is kept there for up to a day, one per working tree, so the next check does not repeat that work; a split index or a sparse checkout keeps none. In a sparse checkout, a tracked file outside the chosen folders counts when it is present and edited, as in `git status`, even with `sparse.expectFilesOutsideOfPatterns` set. This separation holds only while the loop's agent cannot write Looptender's per-user state directory. A loop whose agent can, for example because its writable root is the home folder, is not protected: that agent can also change the loop's own stops, holds and records. `init` refuses a Codex route set to `workspace-write` whose folders contain that directory or the loop's own `state_dir`, and `status` and `doctor` (`sandbox.state_folder`) warn about one. Three results differ from a plain `git status`, always and not only after an upgrade. Changes inside a submodule do not count as progress, and neither does moving a submodule to another commit until that is committed in the repository itself. A staged rename counts as two changes, one file removed and one added. Content filters such as Git LFS do not run, so a filtered file is compared by the size and time Git recorded for it: one that was touched but not edited counts as changed until Git next refreshes its index, and an edit made within the same second as the checkout that keeps the file's size is not seen until the file changes again. A fresh checkout has no changes. Worktrees are read four at a time, and one check gives Git at most a minute for every worktree of every repository together, and each git command at most 30 seconds. A worktree that cannot be read, or reading that does not finish in that minute, means the check cannot verify progress and does no automatic work for that check. The reason names the first worktree in `git worktree list` that was not read, and says whether that worktree's own git command did not answer or the minute ran out while reading had got to it. A repository with hundreds of worktrees left by finished lanes takes longest: remove the ones no longer used.

Without `repositories` the no-progress flag is not available: it reads "not available: no progress source is configured", never "no progress".

Idle wakes follow the supervisor's check cadence, subject to other gates. `min_wake_interval` spaces stall nudges; it does not throttle idle wakes. `max_nudges` resets when a turn ends and is not a loop-wide work budget. Without `idle_spacing`, which is the default, an idle session is woken at every eligible check, except near the cap of `loop.limits.max_sends`, where an idle wake after one that changed nothing is withheld. Such a loop's `status` counts the idle wakes that followed one which changed nothing; see [before turning it on](#spacing-idle-wakes-that-changed-nothing).

### Spacing idle wakes that changed nothing

**Where the key comes from.** A configuration without `idle_spacing` is not spaced, and no command adds the key to an existing configuration. Since v0.4.0, `init`, and so the BB plugin's setup, writes `idle_spacing: {first: 10m, max: 50m}` into a new loop's configuration unless the person declines it (`--no-idle-spacing`, or the option in the plugin's form), and leaves it out for a session it only observes. The 50-minute cap is what setup writes, kept under an assumed one-hour prompt-cache lifetime; it is not the key's default, which stays `max: 2h`, and the saving is unmeasured. Details in [setup](setup.md#scripted-setup).

In v0.3.0, fixture-tested only. With `progress.idle_spacing` set, an idle session whose previous idle wake changed nothing looptender can see is not woken at every check. After one such wake the next waits `first` (default `10m`, at least `1m`) from it; each further one in a row doubles the wait, up to `max` (default `2h`, at least `first`, at most `24h`). At the defaults: 10m, 20m, 40m, 80m, then 2h. Here "changed nothing" never means the agent did nothing: it means none of the watched facts below changed, and a new file is not among them until Git tracks it.

```yaml
loop:
  progress:
    idle_spacing: {first: 10m, max: 2h}
```

"Changed" means only these structured facts, compared between the last idle wake and the current check. Any one of them starts the spacing over, and the next check wakes at once:

- the Git progress fingerprint (only with `repositories`);
- a new child outcome notice in the session's log (BB only), except one in which every lane completed (below);
- a turn looptender did not ask for (BB only): a person typing in the thread, a message from another agent or a `bb thread tell`, or a notice. Read from the log's typed events only: the count of turn requests (a provider's retry of a request excluded) and of turn starts. After an idle wake the count must have grown by exactly the wake's own request and its one turn; any other request or turn starts the spacing over, including a message queued into the wake's own turn;
- another turn in a headless runner (Claude Code, Codex and agents defined in configuration; from v0.6.0, fixture-tested only): the runner keeps a record of the last turn it started. After an idle wake that record must name the turn the wake started; any other turn, such as one started by a lane-result or switch-back wake, starts the spacing over. The first check after upgrading counts as a change once, because the comparison now includes this fact, so the spacing starts again from `first`;
- the goal revision;
- any change to `control.json`, which includes `resume`, `pause`, `enable` and a person's answer to a hold;
- the target or what set it: a handoff, a switch-back, a `retarget`, a timing step;
- the session seen in error: the error and the recovery that follows;
- which direct lanes (children) are in error, from BB's child listing status (BB only): a lane entering error or leaving it. Since v0.5.0, fixture-tested only: the same lanes still in error are not a change. The wake that first tells the session about a lane in error carries a child-error notice and is never spaced; after that, a lane left in error no longer keeps every idle wake unspaced, as it did before. The first check after upgrading counts as a change once, because the comparison now includes this fact.

A loop with no `repositories` still has every other fact. The rule never reads transcript or message text, and never infers that there is nothing to do: it only notices that none of these facts moved.

**A lane completion BB already delivered is not a change.** Since v0.5.0, fixture-tested only. BB tells a coordinator that a direct lane finished with a typed notice, which starts a turn of its own in the coordinator's thread. Once that turn has ended, the coordinator has been told; waking it again at once only repeats the news. So a notice in which every lane completed (`child-completed`, or a `child-outcome-batch` whose outcomes are all `completed`) and its own turn are left out of the comparison, and the spacing goes on as if they had not happened: the next idle wake is due when it would have been, and the count of unchanged wakes (and so `hold_after`) carries on. Everything else about a lane still starts the spacing over: a notice that names a lane that failed or was interrupted, alone or in a batch; a completion queued into another turn instead of starting its own; a lane's message (`bb thread tell`), whose text looptender does not read; a direct lane entering or leaving error; and a pending interaction still holds for a person first. Read from the notices' typed fields only, never their text. The BB adapter's own log summary keeps two more counts for this; `state.json` is unchanged, and a summary saved by an earlier build reads the same way until its first such notice. The same comparison feeds the counts kept while the key is off.

An idle wake counts as having changed nothing only once the adapter accepted it and the turn it started has ended. A send that failed is not recorded: the next check wakes again, as it would without the key, and the attempt still counts toward `max_sends` and the other per-attempt caps as before. On BB the turn has ended when the log holds the wake's request and its turn start and the thread is idle again; until then the next idle check is not spaced. On Claude Code and Codex headless and agents defined in configuration, the session is idle only once the turn's process has exited and its result reads as finished; while it runs the session is active, and a failed turn is an error, so neither is spaced. An adapter with no turn fact (Grok Build, Antigravity, the process adapter and sessionpipe) treats any later idle check as the turn having ended. If the clock is set back so that the last idle wake appears to be in the future, the wait counts as passed and the session is woken.

It only spaces. Unless `hold_after` is set (below), it adds no hold; it never shortens any other wait, and never overrides a stop, pause, hold, the operating window, child-work suppression, a limit wait or the error rules, all of which come first. A switch-back and a child-error notice are not idle wakes and are never spaced. A spaced check sends nothing, so it spends no `max_sends` and refunds none. The daemon keeps its usual interval; a check that comes before the next idle wake is due records `idle; no commit or tracked-file change seen since the last idle wake (files Git does not track yet are not counted), so the next one is spaced` (cause `idle_unchanged`) and does nothing else. A new file the agent wrote is one of those until it is added to Git: the [fingerprint](#progress) never reads untracked files, so `git add` or a commit is what makes it count. Builds before v0.7.0 word it `idle; previous idle wakes changed nothing looptender can see; next idle wake spaced`.

`status` prints an `idle spacing:` line with the next idle wake's due time and the fixed reason code `idle_unchanged`; `status --json` has `idleSpacing` with `nextIdleWakeAt`, `wait`, `unchanged`, `spacedTotal` and `days`, the count of spaced wakes per UTC day and reason code, kept for 31 days. That history is diagnostic only and never a decision input. The record lives in `state.json` and survives a restart.

**Before turning it on.** v0.4.0, fixture-tested only. A loop that does not set the key is woken exactly as before, and each check that sends an ordinary idle wake also records, in `idle-repeat.json` in the state directory, whether that wake followed an idle wake after which none of the facts above changed, and whether the rule at its defaults (`first: 10m`, `max: 2h`) would have made it wait. `status` then says, for example:

```text
idle spacing: off; of 40 idle wake(s) counted while idle spacing was off, on UTC days since 2026-11-16, 14 followed one after which no commit or tracked-file change was seen (files Git does not track yet are not counted); progress.idle_spacing at its defaults (first 10m0s, max 2h0m0s) would have made 9 of them wait (an estimate; none was withheld)
```

`status --json` has the same figures in `idleSpacing.whileOff`: `availability` (`recorded`), `since`, `wakes`, `unchanged`, `wouldWait`, `replayFirst`, `replayMax` and `days`, per UTC day and kept for 31 days. `whileOff` is absent while the key is on, and while it is off with nothing counted.

What the counts cover: only idle wakes sent by a build that keeps the record, while the key was off and the record could be read. Wakes sent while the key was on, by an earlier build, or while the record was unreadable are not in them, so they are not every idle wake since `since`, which is the first UTC day with a count. `wakes` and `unchanged` are records of what happened. `wouldWait` is an estimate of a loop that ran differently: it replays the rule over the wakes that were sent and takes a wake that changed nothing to be one that would have changed nothing whenever it was sent. It counts wakes, not tokens or allowance, and is not a measured saving. Its counts and estimates decide nothing, and nothing turns the key on: that stays a person's edit of the configuration. One decision reads whether the last idle wake changed nothing: near the cap of `loop.limits.max_sends`, an idle wake after one that changed nothing is withheld (since v0.5.0; see [renewing the send allowance](design/send-allowance-renewal.md#near-the-cap-idle-wakes-that-changed-nothing-go-first)). A failed send, a dry-run check and a check with the key on add nothing to it; a session seen in error ends the run of unchanged wakes, and a direct lane entering or leaving error is a change, as under the rule.

The record is its own file with a `version` (1), so the state format does not change and an earlier build neither reads nor rewrites it. A record that cannot be read, is larger than 16 KiB, has another version, or holds counts or days that could not have been counted (more than 31 days, days out of order or not dates, `wouldWait` above `unchanged` or `unchanged` above `wakes`) is left exactly as it is, and no check adds to it. `status` then says so instead of showing figures: `idle spacing: off; the record of idle wakes (idle-repeat.json) cannot be read or is not this build's; nothing is counted until it is removed`, and `whileOff` is `{"availability": "unavailable", "reason": "record_unreadable"}`. Removing the file starts the count again. With idle wakes spaced on record from an earlier time with the key on, that history follows on the same line.

**Holding after repeated unchanged wakes.** v0.4.0, fixture-tested only, and off unless set. Spacing alone still wakes an idle session every `max` for as long as the loop is enabled. With `hold_after: N` (a whole number from 1 to 1000; `0` or absent never holds), the idle wake that would follow N idle wakes in a row which changed nothing is not sent: the loop is held for a person instead.

```yaml
loop:
  progress:
    idle_spacing: {first: 10m, max: 2h, hold_after: 6}
```

At these values, six wakes that change nothing go out at 0, 10, 30, 70, 150 and 270 minutes, and the hold comes when the seventh would be due, two hours after the sixth. The hold is taken only in place of a wake the spacing would send, so anything that changes while the wait runs (a commit in a tracked repository, a person's message on a BB thread, a goal revision, any control change) prevents it and starts the count over. It is an ordinary hold for a person: `status` shows `N idle wake(s) in a row with no commit or tracked-file change seen (files Git does not track yet are not counted; loop.progress.idle_spacing.hold_after); inspect the work, then resume: the session is woken again and the count starts over`, (builds before v0.7.0: `N idle wake(s) in a row changed nothing looptender watches (…)`), the history records the check with the cause `idle_unchanged_hold`, and `resume` (a control change) wakes the session at the next check with the count at zero. Nothing is sent to the session about the hold, and it does not mark the loop finished.

It never holds when the comparison is missing a fact: a loop with no `progress.repositories`, where a commit would go unseen and a session that commits on every wake would look unchanged; an adapter with no turn fact (Grok Build, Antigravity, the process adapter and sessionpipe), where another turn would go unseen; or a goal record that cannot be read. Such a loop is spaced as without the key. `validate` refuses `hold_after` above 0 on a loop with no `progress.repositories` and names both keys, since there the key could never act. It also never holds while a direct lane is working or in error, when the wake would carry a child-error notice, in a dry run, or for an observed session that opted in to wakes, which is woken as without the key.

The count starts when the key is set. Setting `hold_after`, or changing its value, starts the count of unchanged wakes over (and with it the spacing's wait), so wakes from before never count toward a hold and a loop that was already past N is not held at its next check. Removing the key starts the count over once more. A loop that never sets the key is not affected. Stop, pause, an existing hold, completion, the deadline, the send limit, the operating window and the error rules all come first and keep their own reasons. A build from before this key refuses a configuration that sets it.

**Known limits.** Anything that is not one of the facts above is invisible to the rule, and a wake can be late by up to `max` unless something else changes. Choose `max` with that in mind. What does not start the spacing over:

- a CI result or a review: a coordinator idle and waiting on CI is the typical case;
- work that makes no Git change, or any Git change when the loop has no `repositories`;
- a person's activity the adapter cannot see: on any adapter other than BB a person's message is not a fact (a person reaches a headless session only outside looptender, for example by resuming it in a terminal, which the runner does not record), and on BB a person's work outside the thread (in a lane, in a terminal, on GitHub) is not one either;
- a lane that ends without a child outcome notice in the parent's log, or one whose completion notice BB delivered with its own turn (above);
- a lane parked with a pending provider retry, for example on a rate limit: BB lists it as idle, not in error, and seeing the retry would take a further `bb provider-retry status` call per lane, which looptender does not make for this rule (a follow-up);
- an edit to the configuration file, other than turning the key off, which clears the record;
- a daemon restart: the record persists in `state.json`, by design.

The cap is not derived from any provider's prompt-cache lifetime, which this project does not know.

**What it changes on a headless loop.** Measured with stand-in Claude Code and Codex CLIs over a simulated idle day at the default 5-minute check interval, where every turn finishes and changes nothing ([`TestScenarioHeadlessIdleDay`](../internal/scenario/headless_idle_day_test.go)): without the key, 288 wakes a day; with setup's `{first: 10m, max: 50m}`, 31; with `hold_after: 6` added, six wakes, then a hold for a person about four hours in. Every wake resumes the exact saved session and carries the whole wake policy and task (about 7.7 KB in the scenario's setup; a real task adds its own length); with `loop.prompt_goal_on_change` the goal is the only part sent as one line ([`TestScenarioHeadlessIdleSpacingMustWake`](../internal/scenario/headless_idle_day_test.go)). Tokens and provider cost were not measured: a resumed turn also reads the conversation so far, which these figures do not include.

### Idle wakes and the prompt cache

v0.4.0, fixture-tested only. A provider that caches the conversation's prompt makes a turn that starts while the cache is alive read its history cheaply, and a turn that starts after it has expired pay for the whole history again. Whether an idle wake came inside or past that lifetime is therefore the difference between a cheap wake and an expensive one. looptender counts it, for every loop and with nothing to turn on:

```text
idle wakes and the prompt cache: of 20 idle wake(s) counted on UTC days since 2026-11-16, 12 warm, 5 cold; warm and cold labelled from turn times against a lifetime of 1h0m0s, an estimate that leans warm near the lifetime; 3 unknown (nothing on record to label them from); lifetime 1h0m0s (default; an assumption, not a provider guarantee); none was withheld or moved
```

`status --json` has `wakeCache`: `availability` (`recorded`), `lifetime`, `lifetimeSource`, `since`, `warm`, `cold`, `unknown`, `fromTokens`, `timesLeanWarm` (true when any label was made from turn times, which lean warm as described below), `days` (per UTC day, kept for 31 days), `spacingPastLifetime` and `spacingMax`. The line says what the warm and cold labels were made from beside those two figures; the unknown count has no source. The object and the line are absent until an idle wake has been counted.

**It is evidence only.** A wake is labelled after the adapter accepted it. No wake is withheld, delayed, moved or sent because of a label, the spacing rule does not read it, and no decision, hold, handoff or report does. Nothing here keeps a cache warm.

**How a wake is labelled.**

- **From turn times** (BB loops, headless Claude Code, Codex and custom runner loops, Grok Build (`cursor`) loops, Antigravity ACP loops and, from v0.7.0, `process` loops whose status command reports `endedSecondsAgo`). The label compares the time of the wake with the time the previous turn ended: `warm` when less than the lifetime passed, `cold` when the lifetime or more passed. On a BB loop, the turn's end is the time BB gave its `turn/completed` event in the thread's log: the event's own time, and none when BB gave no time, one that cannot be read, or one after the check that read it; only the event's type and time are used. On a headless runner loop (`claude`, `codex`, `custom`), a Grok Build (`cursor`) loop, or an Antigravity ACP loop, the turn's end is the modification time of the finished turn's `exit` record observed on that check, and none before any turn has finished, while a turn is starting or running, while an Antigravity ACP turn is waiting on a person, after a crashed or unconfirmed turn, or when the run metadata is incomplete. It is an estimate against the assumed lifetime and it leans warm: the cache's clock starts at the turn's last request, somewhat before the turn ended, so a wake labelled warm close to the lifetime may still have missed the cache. A wake labelled cold came after the lifetime by either clock.
- **From token counts**, where the agent reports them per turn. When the turn an idle wake started reports its input tokens and the tokens read from the cache, and no cache-write count, the wake's label is replaced: `warm` when at least half of the input was read from the cache, `cold` when less was. `fromTokens` counts these. Counts of any other shape are not read, and the label from times stays. Today a headless Codex loop reports such counts, and a Grok Build loop over ACP when it sends no cache-write count. **A BB loop reports no per-turn token counts to looptender, for Claude Code or for Codex, so every BB wake is labelled from turn times.**
- **Unknown** when neither is there: no turn end on record (the first wake before a turn has finished or after a build with this change starts, a log that could not be read, a check that did not scan the log, a `turn/completed` event with no usable time, a crashed or incomplete headless turn, or an adapter that does not report turn-end times), or a turn end later than the wake. Unknown is never a guess in either direction.

**The lifetime.** `progress.prompt_cache_lifetime` (default `1h`, `1m` to `24h`). The default is an assumption. Anthropic's documentation gives five minutes as the default lifetime of a cached prompt and one hour as an option, each counted from the start of the request that wrote or read the cache, and does not say which a subscription session gets; one hour is what a Claude Code client has stated for its own subscription sessions, and it has said that a session in usage overage drops to five minutes. Other providers differ. Set the key to what you believe applies; `lifetimeSource` says whether the figure was configured or is the default. Changing it starts a new record at the next idle wake, since the old labels were made with the old lifetime.

**When the spacing can go past it.** With `idle_spacing` on and its `max` longer than the lifetime, the line ends `; idle_spacing.max 2h0m0s is longer than that lifetime, so its longest waits can come past it and wake cold, depending on how long the turn before ran`, and `spacingPastLifetime` is true. "Can", because the two clocks start at different moments: a spacing wait runs from the previous wake's send, and the lifetime from the end of the turn that wake started. A wake after a wait of W comes W minus that turn's length after the turn ended. So a `max` equal to the lifetime always wakes inside it, and at the defaults (`max: 2h`, lifetime `1h`) the waits of 10, 20 and 40 minutes are inside it, a wait of 80 minutes is past it only when the turn before ran under 20 minutes, and a wait of 2 hours is past it unless that turn ran over an hour. The counts above say what actually happened. Nothing is changed for you; choosing a `max` under the lifetime, or `hold_after`, is a person's edit.

The record is `wake-cache.json` in the state directory: a `version`, the lifetime, the latest wake's time and label, and per-day counts. It is its own file, so the state format and the incident journal do not change and an earlier build neither reads nor rewrites it. One existing file does gain a field: the BB log summary (`bb-cursor.json` under the target's directory) now carries `turnEndedAt`. It is not part of the state format; an earlier build ignores the field when it reads the summary and drops it when it next saves, so after going back to one and forward again the next wake is unknown until a turn completes. A record that cannot be read, is too large, has another version or holds counts that could not have been counted is left as it is, nothing is counted, and `status` says `idle wakes and the prompt cache: unavailable; ...`; removing the file starts the count again. A failed send and a dry run count nothing.

Not verified: a live provider, whether a subscription allowance counts a cached read for less (no provider documents it), and the lifetime itself.


## limits

These optional fields are the loop-wide bounds on repeated automatic work. None has a default: with all omitted, an idle session is woken on every eligible ordinary check for as long as the loop stays enabled and no control hold applies. The `progress` and `errors` caps bound one stalled turn or one error episode and reset afterwards. See [bounds on repeated work](operations.md#bounds-on-repeated-work). In v0.2.0, `validate` and `status` warn when all are unset; the warning changes no behavior or exit code.

| Field | Default | Holds the loop when |
| --- | --- | --- |
| `deadline` | none | A check starts at or after this absolute time. |
| `max_sends` | none (`0` disables) | This many automatic send attempts have been reserved in the state directory since the allowance last renewed. |
| `max_tokens` | none (`0` disables) | From v0.6.0, fixture-tested only. Cumulative tokens in `usage-ledger.json` across all five token classes (`input`, `cachedInput`, `cacheWriteInput`, `output`, `reasoningOutput`)—including cache read and cache write tokens—reach or exceed this cap at turn end. |
| `max_cost_estimate` | none (`0` disables) | From v0.6.0, fixture-tested only. Cumulative runner-reported USD cost estimates in `usage-ledger.json`, [each turn at its own cost](operations.md#ledger-turn-cost), reach or exceed this cap at turn end (up to `1000000`). Based on runner-reported estimates only; not a substitute for provider-side spend caps. |
| `no_progress_timeout` | none (`0` disables) | The Git fingerprint of `progress.repositories` has not changed for this long. v0.6.0 excludes recorded time paused or awaiting a person while the loop is enabled, a later change (unreleased) also excludes time between checks that both read an [observed chat as closed](sessionpipe.md#a-closed-chat-waits), and [a person's Resume](operations.md#a-persons-resume-renews-the-no-progress-limit) of this hold starts a fresh period. With `progress.lanes`, a lane starting or finishing a turn within the last timeout extends it, at most `progress.lane_extensions` times without Git progress. |

A person's [reply](operations.md#answering-a-waiting-loop) is not an automatic send: delivering one does not count toward `max_sends` and does not renew it. Replies have their own fixed caps, not configurable: at most 4 waiting and 8 KiB each per loop, and at most 20 delivered per loop per UTC day.

`loop.limits.max_child_successors` (default `10`; `0` means the default; at most `50`) caps the successor threads a loop creates over its life to replace child lanes blocked on another provider, at most 5 per handoff or command; see [replace blocked child lanes](transfer.md#replace-blocked-child-lanes). It is not a bound on repeated work and is separate from `max_sends`.

`loop.limits.max_new_threads` (default `3`; `0` means the default; at most `10`) is separate: it caps the BB thread creations a loop attempts for handoffs to candidates with `bb.new_thread`, and is not a bound on repeated work. Every attempt not proven refused counts, and two are never made less than one hour apart (fixed). A person's move from Studio is not counted here: it keeps the hour's spacing and counts toward `loop.limits.max_person_threads` instead (default `3`; `0` means the default; at most `10`), which only a person renews in Studio ([person move](design/person-move.md)). See [hand off to a new conversation](fallbacks.md#hand-off-to-a-new-conversation).

A [message from another loop](operations.md#messages-between-loops) is never a send: it rides a wake the loop sends anyway, so it reserves nothing against `max_sends`, never renews the allowance, and is withheld with that wake when the allowance withholds it.

A reached limit persists an awaiting-user hold; it does not cancel a running or queued turn. Stop, pause and the other control holds take precedence over all loop-wide limits. When several are reached at once the hold names the first of `deadline`, `max_sends`, `no_progress_timeout`, `max_tokens`, `max_cost_estimate`. `max_tokens` and `max_cost_estimate` are evaluated at turn end (idle or error) after settling `usage-ledger.json` for that check, so a turn whose completion crosses either cap holds immediately without waking another turn; active turns are never cancelled. `max_tokens` counts all token classes including cache read and cache write tokens so cached-prompt spend cannot bypass the cap; `max_cost_estimate` relies solely on runner-reported cost estimates (not provider billing) and is not a substitute for provider-side spend caps. Both are opt-in (`0` or omitted disables each independently) and fixture-tested only. The `await_user` report for a `max_sends` hold carries `"hold": "send_limit"` in its data, and one for a hold over a metered route's spend `"hold": "spend"` (both from v0.6.0), so a receiver, and [away mode](away-mode.md#digests-while-away), can tell them apart without reading text.

Optional `loop.limits.deadline` is an absolute RFC3339 timestamp including a timezone, for example:

```yaml
loop:
  # Other loop fields omitted.
  limits:
    deadline: "2030-01-01T18:00:00Z"
    max_sends: 20
```

At or after this time, the next ordinary check persists an awaiting-user hold before automatic provider observation, yield commands, fingerprints or probes. Stop and existing control holds retain precedence. Omission or an empty string leaves existing behavior unchanged. Past timestamps are allowed and hold on the next check. See [operations](operations.md#loop-deadline) for restart, resume, manual-command and clock semantics. This field is available in v0.1.3 or newer. Optional `max_sends` is a nonnegative integer (zero/omitted disables accounting). It caps automatic send attempts made while enabled, including failed sends, recovery and handoffs; the count survives restart and a terminal resume. Since v0.5.0: it renews in windows on a transfer to a new owner generation and on a person's Resume in Looptender Studio; see [renewing the send allowance](design/send-allowance-renewal.md). See [send allowance behavior](operations.md#total-send-allowance). Optional `no_progress_timeout` is zero/off or a duration of at least `1m`, and requires `progress.repositories`. It holds after elapsed time without verified Git metadata changes, including idle turns. Downtime counts through v0.1.5; v0.2.0 does not count time in which no check ran (beyond one usual interval) or in which the connectivity check found the network down. See [no-progress semantics](operations.md#no-progress-timeout). These limits require v0.1.3 or newer; monetary enforcement is not implemented.

## window

This is optional. `tz` is an IANA zone name. `days` maps `Mon` through `Sun` to a `["HH:MM", "HH:MM"]` span, and the end is exclusive. A span whose end is earlier than its start (or the same) runs past midnight. Its key is the day it starts. Days that are not listed are closed. Scheduled probes also run only inside the window.

Times are read on the local clock in `tz`, including on the days it changes for daylight saving: a `22:00` start opens at 22:00 local time whatever the offset. Each time means the first moment on its day at which the local clock shows that time or later:

- A time the clock skips when it is set forward (for example `02:30` in New York on Sun 10 Mar 2030, when 01:59 is followed by 03:00) opens or closes the window at that jump. A span that lies wholly inside the skipped time is empty that day.
- A time the clock shows twice when it is set back (for example `01:30` in New York on Sun 3 Nov 2030) means its first occurrence. A span ending at `01:30` is closed through the repeated hour; a span starting at `01:30` stays open through it.

Released in v0.2.0; before, a span's times on a day the clock changed were counted in hours from midnight, so every edge after the change was off by the size of the change.

## timing

Collection was released in v0.2.0 (U3); step decisions and applying BB steps (U4/U5) are fixture-tested in v0.4.0, part of the planned [usage-aware timing](roadmap.md#usage-aware-timing-planned). Off by default. Turned on, it probes the loop's first route on a schedule, including while the loop runs on it, so that its allowance has usage readings to [project](fallbacks.md#reading-history-and-projection). With `steps` configured, it moves the loop between them at turn boundaries: up to the ceiling near a reset that would otherwise leave much of the allowance unused, down a step when the readings project it running out before its reset, and back to `primary` when that reason passes. Without steps it only collects readings and changes no route; `validate`, `status` and `doctor` say which: `timing: collecting usage readings for the first route (…) and moving between its steps (…) up to … at turn boundaries`.

The preview is withheld when `control.json` or `state.json` cannot be read, or the followed standard route list cannot supply the configured steps. The existing unreadable-record evidence and route-list warnings remain; an absent preview means no conclusion, not a stay decision or healthy route. Restoring valid records and routes restores the preview on the next status read. Invalid explicit timing fields still fail validation.

```yaml
loop:
  provider: claude-code          # or set loop.probe
  fallbacks: fallbacks.yaml
  probe: {model: example-small}  # optional; the probe's model, see below
  timing:
    enabled: true
    windows: [seven_day]         # the provider's window keys timing acts on
    near_reset: 6h               # default
    probe_every: 12h             # default
    steps: [example-small, primary, example-large]  # cheapest to strongest
    ceiling: example-large       # default: the last step
    unused_at_least: 0.25        # default
    down_at: 0.95                # default
    min_on_step: 2h              # default
    reserve: 0                   # default: keep no reserve; 0.15 keeps 15%
```

| Field | Default | Meaning |
| --- | --- | --- |
| `enabled` | `false` | Turns timing on. Each probe is a small paid request. |
| `windows` | required when on | The usage windows timing acts on, by the provider's own keys as `fallbacks list` shows them (for example `seven_day`). Keys are not interpreted. |
| `near_reset` | `6h` | How close to a named window's reported reset counts as near, between 1m and 168h. |
| `probe_every` | `12h` | The interval between timing probes of the first route; at least 1h. |
| `steps` | none | The routes timing may move between, cheapest to strongest, by ID: `primary` and fallbacks in the first route's group, switched on, each on the loop's own BB thread with its own `bb.model` or `bb.reasoning`. The order is yours; looptender never ranks models or effort levels. Without steps timing only collects readings. |
| `ceiling` | the last step | The strongest step timing may use, at or above `primary`. |
| `unused_at_least` | `0.25` | The unused share near a reset that makes timing step up, finite, above 0 and below 1. |
| `down_at` | `0.95` | The projected use at reset that makes timing step down, finite, above 0 and at most 1. |
| `min_on_step` | `2h` | The least time between timing moves, except the return at a reset; between 1m and 168h. |
| `reserve` | `0` | The share of each named window kept for your own use, which timing never plans to spend: at least 0 and below 1. With a reserve, timing steps up only while more than it would remain, and steps back or down as soon as the readings project the window reaching into it. `0` keeps none and every rule is as without it. Like `down_at`, a step down is not made within `near_reset` of the reset; a step up made for it is stepped back. Set it with `looptender timing set -c CONFIG --reserve 15%` (or `--loop NAME`; `--dry-run` previews); lowering it is a person's, from an ordinary terminal outside BB, or from a panel a person opened there. Each change made by the command or the panel is recorded in `timing-reserve-changes.json` in the loop's state directory: from and to, the kind of caller, `command` or `panel`, and when (the last 20; a hand edit is not recorded). `timing show -c CONFIG` lists the recent ones. |

Timing needs `loop.fallbacks` or `loop.routes: standard` (the resolved list's `probe.daily_cap` and `probe.timeout` apply) and a way to probe the first route (`loop.provider` of `claude-code` or `codex`, or `loop.probe`); `validate` refuses it otherwise and names what is missing. It is not available for Grok Build loops.

Multi-step previews currently need the loop's own `fallbacks.yaml`: the standard route list deliberately excludes routes on the first route's quota group. A followed standard list with unresolved or ineligible step references keeps loading with a `timing preview unavailable` warning and omits `timingWould`. A readable primary-only or no-step standard configuration may preview; support for same-allowance standard steps remains U7. Malformed explicit steps, ceilings, thresholds and durations still fail validation.

When timing probes run:

- Every `probe_every`, counted from the last scheduled probe of the first route or its last passing probe of any tier.
- Once more for each window instance when a named window's reset, from the latest reading, comes within `near_reset`, unless that reading was already taken that close to the reset. The reset time is known from an earlier reading, so this needs no extra probing to time.
- Only where scheduled probes run: inside the loop's `window`, never on a dry run, and not when the network is down or the check has no time left. They count against the first route's own `probe.daily_cap`, and none runs when the fallbacks file sets `probe.scheduled_disabled` (`validate` warns).

**What it costs.** `validate`, `status`, `doctor` and `fallbacks check --dry-run` state it, for example: `about 14 small paid probes a week for this allowance at a 12h cadence, plus one as each named window (seven_day) nears its reset, never above probe.daily_cap (6 a day); on example-small, the probe model`. The probes use `loop.probe.model` when set, otherwise the route's own model.

**What the readings cover.** A probe reports the windows its model reports. A window for one model alone is reported only on a probe that uses that model, so it is read only when the probe's model is the route's own model; a cheaper probe model does not report it. The cost line says which applies. Probing on the route's own model to read such a window is not offered yet; it would be a separate choice with its cost stated.

**Where the readings come from.** A probe runs the CLI on this computer with its sign-in, or `loop.probe.env`. For a loop on a BB thread that may not be the account BB uses for the thread; `validate` and `doctor` warn whenever timing is on for a BB loop.

**What it decides.** At each check timing decides, from recorded facts only, with the rules below, and `status` (text, and `timingWould` in JSON) says what it would decide at the next turn boundary. The rules are tried in order and the first that applies decides, even when it decides to stay. Each decision names its rule and a reason code, both stable:

1. `gate`: timing stays when no steps are configured (`no_steps`), the loop is held (`held`), the session is in error (`in_error`), another move was decided in the same check (`other_move`), the session's last observed state is unknown (`unknown_state`), the check is not at a turn boundary (`turn_not_ended`), the failover rules moved the loop to the route it is on (`on_fallback_by_failover`), a person moved it and the window it was moved in has not reset (`retargeted`), a person's [timed model switch](operations.md#a-model-for-a-while) is on record for the route or its record cannot be read (`model_switched`), or it is on a route that is not a step (`not_on_step`). Timing never moves a loop off a route the failover rules chose.
2. `return_at_reset`: after a timing move, once the reset that move was for has passed, back to `primary` (`reset_passed`), however long ago the move was.
3. `step_back_early`: after a step up, when the readings taken since then project the window running out before its reset, back to `primary` (`runs_out_since_step_up`); with a `reserve`, also when they project it reaching into the reserve (`into_reserve_since_step_up`).
4. `step_down`: when a named window, from readings taken since the last timing move with the newest within the fallbacks' `probe.ttl`, is projected at `down_at` or more with more than `near_reset` left, down one step (`projected_over_down_at`), never below the cheapest (`at_floor`); with a `reserve`, also when it is projected into the reserve (`projected_into_reserve`).
5. `step_up`: when a named window resets within `near_reset`, a reading no older than 1h shows at least `unused_at_least` unused and no other named window is at or projected at `down_at`, straight to the ceiling (`near_reset_unused`); once per window instance, even after a step back in between (`already_stepped_up`), not above the ceiling (`at_ceiling`), not while another named window is high (`other_window_high`: at or projected at `down_at`, or into the reserve), not while the window has no more than the `reserve` unused or its readings project it reaching into the reserve by the reset (`reserve_reached`), and not after timing gave up on that step up for the window instance (`gave_up`).
6. `nothing_due`: no reading (`no_reading`), none of the named windows reported (`no_named_window`), a reading too old to step up on (`reading_too_old`), projected under `down_at` (`projected_under_down_at`), or not projectable (`cannot_project`).

Rules 3 to 5 wait `min_on_step` after the last timing move (`too_soon`). They do not move to a step that [rests after a limit](fallbacks.md#the-list-from-top-to-bottom) (`step_resting`, unreleased); going back to the first route is not affected. A missing, stale or malformed reading never leads to a move. `status` cannot see a turn end, so it decides as if the next check found one; the gates it can read from records still apply. Disabled supervision gives a held gate; missing, empty, unknown or unrecognized observation evidence gives the conservative `refusal_or_unknown` gate. Only known idle/active observations allow the next-boundary move preview; error, pending, stopping and awaiting-input observations remain gated. Without steps, the collection-only message still applies.

**Before turning it on (since v0.5.0).** `looptender timing preview -c CONFIG [--since 168h] [--json]` replays these rules over the first route's recorded readings, with the settings in `loop.timing` whether `enabled` is set or not, and says what timing would have done, for example `Sat 2030-03-09 14:00Z: step up to example-large: the seven_day allowance resets in 6h 0m with 40% unused (reading 0m old); for 6h 0m`. It runs no probe and writes nothing. It decides with the same function a check uses, at a check every `daemon.interval` (at least 1m) and at the reset a step was for, on the readings recorded before that check: a reading is stamped while the check that takes it runs, so the next check is the first to act on it. The replay's checks start at the first kept reading, not at the loop's own check times, so a move is placed to within one check interval. It assumes the loop started the period on `primary` and that every check ended a turn with nothing holding it and no other rule moving it, so the gates of rule 1 never apply. It says "can't tell" with the reason when no steps are listed, the ceiling is not a step, no window is named or no reading of a named window is recorded. A window's readings are dropped when it resets, so only each window's current instance can be replayed: the preview says "can't tell" before the first kept reading, and for a named window whose readings start later it marks each move that window might have changed. When a window holds as many readings as are kept, older ones may have been dropped, and moves until its newest reading are marked too. With timing off, the near-reset probes timing adds are not taken, so readings are sparser and the preview can miss a step up that timing on would make. The panel shows the last week's preview on a loop's page as counts (steps up, down and back, and hours off the first route), with these limits in its tooltips. The BB plugin does not show the preview.

**Steps are BB routes on the loop's own thread, for now.** A step changes the model and effort of the conversation the loop is in; it never starts a new one. So every step must be a fallback naming the loop's own BB thread, with its own `bb.model` or `bb.reasoning`, and the loop must set `bb.model` (and `bb.reasoning`, when a step sets one), so that returning to `primary` sets the thread back. A step that sets only its model takes the first route's effort, and one that sets only its effort takes the first route's model, so an effort never carries over from the step before. `validate` refuses anything else and says why. Headless Claude Code and Codex loops keep a separate session per route, so they cannot have steps yet.

**How a step is made.**

- Only at a turn boundary: when the engine wakes an idle session whose turn ended, and before that wake, so the next turn runs on the new route. An idle session the engine does not wake (a retry or lane scan it could not verify, lanes working, an interaction or queued messages pending, background jobs, outside the window, the network down) is not stepped either. Never in a check that made another move (a handoff, a switch-back, a route that left the configuration). A step sends no message of its own and uses no send allowance.
- It is recorded in `state.json` before the thread is changed. Then the thread's model and effort are set as for a handoff to a route on the same thread (`bb thread update`), and the route, the move and what put the loop there (`targetSetBy: timing`) are recorded.
- The control record is read again just before the thread is changed: a stop or pause written during the check wins, and nothing is changed.
- If the update fails, the route on record stays unchanged and the step intent is kept: the thread may already have changed. BB's send command does not restore a model or effort, so the ordinary wake is withheld until repair succeeds. Failed or skipped repair (including unavailable route inputs, uncertain observation or insufficient time) retains the intent and withholds the wake without spending its send allowance. A later check sets the thread back to the route on record: past stop, pause and the other holds, with its session claimed, only between turns (the session observed idle, with no interaction, lane input, queued messages, lanes or background jobs waiting and no unverified lane, retry or turn evidence), and only with 30 seconds free. A check that ended between recording a step and settling it is repaired the same way. A held, stopped or switched-off loop is not touched.
- Only a step up gives up: after `errors.max_reprompts` failures for one window instance (readings a few minutes apart in their reported reset count as one instance), timing stops trying that step up until the window resets (`gave_up`), whatever other moves are made in between, and reports once. A return to `primary` and a step down are tried again at every turn boundary; the first failure is reported, and again at `errors.max_reprompts` failures.
- Each step applied, each step up given up and each first failure of a return or step down is reported as `timing`, an essential report, on by default; a step applied is reported once the check's state is saved. `status` shows the last move, with its window's reset as it stands now. The check's output carries `timing` with the decision and what came of it. `keepgoing timeline` gives the check its own cause, `timing_step_up`, `timing_step_down` or `timing_return` (kind `timing_move`), and a repair `timing_repair`, each with the decision's rule and reason codes in the record's decisions; the panel words them. These are new values in existing fields of `incidents.json`: a build that supports incident schema 13 but predates these values shows them as unavailable and writes them back that way when it next saves the history. Released v0.2.0 refuses a schema 13 journal; follow the [journal downgrade instructions](diagnostics.md#offline-incident-timeline) before downgrading.

**Leaving a step through configuration.** When the loop is on a step timing chose and timing is turned off, or the step is dropped from `steps`, the next turn boundary returns it to `primary`, recorded as `targetSetBy: configuration`, and `status` says so. When a route the loop is on is removed from its own fallbacks file, or switched off, the loop is moved to `primary` at once as before, and now a later check, between turns, also sets the thread's model and effort to the first route's, as switch-back does. This holds with or without timing, including a fallback a handoff chose. A followed standard list retains its saved current route as before; unresolved or ineligible timing references withhold preview and step authority. A readable primary-only configuration needs no model change.

**The owner's switch for all timing.** `looptender timing off` turns timing off for every loop on this device at once; `looptender timing on` lets each loop's own `loop.timing` setting act again, and `looptender timing show` says which, who changed it and when (`-c CONFIG` or `--loop NAME` adds that loop's own setting and reserve). The switch is one file of its own, `timing-switch.json` beside the standard route list in looptender's user configuration directory, holding the state, who changed it (`person`, `thread <id>` or `supervised session`), when, and the last 20 changes, each with the state it changed from, the kind of caller (`person`, `bb_thread`, `supervised_session`, or `unverified_session` for a panel session not shown to be a person's) and whether it came from the `command` or the `panel`. `timing show` lists the recent changes by kind of caller, never a thread. It never edits a loop's configuration: with it off, `enabled: true` stays as written and `validate` still checks it. Each check reads the switch when it loads the configuration, so a change applies from the next check: no timing probe and no step up or down. A loop timing left on a step returns to `primary` at its next turn boundary, as when its own timing is turned off, never in the middle of a turn. `validate`, `status` and `doctor` say timing is off by the switch. A switch file that cannot be read counts as off, the cautious side, and `timing off` replaces it. Off is allowed for any caller, as a pause is (an agent in a sandbox that cannot write the user configuration directory cannot save it); `on`, which lets timing spend allowances again, is refused from a BB thread or a supervised process and is a person's, from an ordinary terminal. `--dry-run` previews either. The panel offers the switch and the reserve on a loop's page, through the same review and apply steps as the command (see [the panel](dock.md#timing-the-switch-and-the-reserve)); the BB plugin shows a read-only line in the loop's status.

**The owner's effort ceiling (since v0.5.0).** `looptender effort-ceiling set high` sets one effort level that no loop on this device may be configured above; `effort-ceiling show` says which, who changed it and when, and the recent changes by kind of caller, never a thread; `effort-ceiling clear` removes it. It is not `loop.timing.ceiling`, the highest timing step of one loop. The ceiling is one file of its own, `effort-ceiling.json` beside the standard route list and the timing switch, keeping the level, who changed it, when, and the last 20 changes, each with the level it changed from, the kind of caller and `command`. No file is no ceiling. Levels are compared along one fixed scale, `minimal < low < medium < high < xhigh < max`; this is the only place looptender orders effort levels, models are never ordered, and with no ceiling nothing is compared. `validate` refuses a loop, naming the rule (`owner effort ceiling (effort-ceiling.json)`) and the route, when its first route, any route in its list (its own fallbacks or the standard list it follows, a switched-off route included) or the lanes a new-conversation route starts (`bb.child_model`/`bb.child_reasoning`, or the route's own) is configured above the ceiling, or at a level not on the scale, which cannot be shown to be within it. The ceiling skips routes with unstated effort, including [Codex arguments it cannot interpret](#declared-codex-effort). A ceiling file that cannot be read refuses every loop, the cautious side. `doctor` reports the same as warnings. A check reads the ceiling only to start a requested lane (after v0.6.0): lowering it under a running loop never moves, stops or re-routes it, and the loop is reported until its routes are changed. Lowering the ceiling, including setting one where there was none, is open to any caller, as `timing off` is; raising it, clearing it or replacing an unreadable file is a person's, refused from a BB thread or a supervised process. A person is judged as the panel judges a session (#796): a BB thread identity or a loop supervisor marker in this process's environment or in any of its same-user parent processes marks the caller as an agent, so `env -u BB_THREAD_ID` in an agent's shell does not pass; a lowering from such a caller is recorded as `unverified_session`. This is cooperative evidence: a double-forked process that leaves its agent's chain is not caught. Where the chain cannot be read, including every platform other than macOS and Linux (Windows), a raise or clear is refused, the cautious side, so a person there cannot raise or clear the ceiling from the command. `--dry-run` previews a change. The panel and the BB plugin do not show it yet, and most change points (`init`, transfer and the fallbacks commands) do not check it yet; [`routes add`](routes.md), Studio's add-route review and, after v0.6.0, [`lanes spawn`](native-lanes.md#spawn) and the supervisor's start of a requested lane do.

**Failover, switch-back and a person's choice.**

- Timing never moves a loop off a route a handoff chose (`on_fallback_by_failover`). Steps share the first route's group, so on a step a usage limit hands off to another account, never to another step, as on the first route, and the reset the provider reported is recorded for switch-back as for the first route. A handoff from any other route records it as before.
- A step is not confirmed by an exact probe before timing relies on it, unlike a fallback before a handoff. Timing judges the account's windows, which the first route's timing probes read, and a step is on the same account. A window for the step's model alone is not probed. If a step hits a limit, the failover rules apply as on `primary`.
- Switch-back returns only from a route a handoff chose, never from a step timing chose. After a handoff from a step and a switch-back to `primary`, timing does not step up again for the same window instance.
- `keepgoing retarget` is a person's choice, recorded whether or not timing is on: timing waits until the first named window resets, as the latest reading reports it then. With no reading of it at the time of the retarget, the first reset a reading shows after it is saved, and the wait is never moved after that.

**Before going back to an older binary.** A binary from before the reserve refuses `reserve`, and one from before the owner's switch ignores `timing-switch.json`, so timing acts again under each loop's own setting; turn timing off in each loop first if that matters. A binary from before U4 refuses the step fields, and one from before `loop.timing` refuses the whole block. A U4 build can preview steps but does not apply them. An older binary also drops `targetSetBy` and the timing record from `state.json`, after which its switch-back can pull a loop off a timing step. So first run `keepgoing retarget primary -c <config>`, so the loop is on its first route, then remove `steps`, `ceiling`, `unused_at_least`, `down_at`, `min_on_step` and `reserve` from `loop.timing` (for a binary from before `loop.timing`, remove the whole `loop.timing` block).

## context_window

Shown in `status` only. The [context-threshold reset](roadmap.md) is not built: this build never resets, compacts, sends or asks for a checkpoint because of `reset_at`, and never starts a conversation, sends, moves ownership or holds because of `propose_handoff_at_tokens`. `status` shows what each would do; see [context window reset preview](operations.md#context-window-reset-preview) and [context handoff proposal](operations.md#context-handoff-proposal).

```yaml
loop:
  adapter: bb
  context_window:
    reset_at: 0.8                       # share of the context window; no default
    propose_handoff_at_tokens: 350000   # tokens; no default
```

| Field | Default | Meaning |
| --- | --- | --- |
| `reset_at` | none | The share of the conversation's context window at or above which a reset would be due. Between `0.5` and `0.95`. |
| `propose_handoff_at_tokens` | none | The context size, in tokens, at or above which `status` proposes handing the conversation off, once per crossing; it proposes again only after a reading falls to 90% of it. Only on a host that does not compact its context on its own: never on a Claude Code thread, and not on a host whose compaction is unknown, so this build proposes on no host yet ([context handoff proposal](operations.md#context-handoff-proposal)). A whole number from `20000` to `100000000`; a fraction, a quoted number or a share is refused. |

Neither key has a default: each is off when absent, either may be set alone, and a `context_window` block with neither is refused. The two are independent and are not compared, since tokens and a share cannot be compared without the window. Below half a reset would give up a conversation with room left in it; above 95% the provider's own compaction or limit is likely to act first. Only a loop on a BB thread may set either key, because only BB reports a [context window reading](adapters.md#context-window-reading); any other adapter is refused, naming the rule `context_window_reading`. While the loop is on a fallback that reports none, the preview and the proposal say `not_supported`. The reset rule's other limits are fixed, not configured: a reading counts only while no turn is known to have run since it was taken, with a 24-hour safety limit on its age; 6 hours between resets; and at most 2 resets per UTC day.

## model_policy

Since v0.5.0, fixture-tested only. Which providers, models and effort levels you allow for this loop, by role. `status` and `doctor` report against it, and the commands that choose a model refuse a choice outside it (below). It changes no route, thread, lane or wake by itself, and never moves the loop. See the [design](design/model-effort-policy.md).

```yaml
loop:
  model_policy:
    label: example-policy-2030-01     # your own name for this revision; optional
    loop:                             # the loop's own conversation, on any route
      - {provider: example-provider, model: example-model-large, effort: [high, xhigh]}
    lanes:                            # conversations started under the loop
      - {provider: example-provider, model: example-model-large, effort: [medium, high]}
      - {provider: example-provider, model: example-model-small}   # any effort
```

| Field | Meaning |
| --- | --- |
| `label` | Optional. Letters, digits, `.`, `_`, `:` or `-`, at most 64. |
| `loop` | Entries for the loop's own conversation: the first route and every route in its list, switched on or not. |
| `lanes` | Entries for lanes. Compared with the successor lanes a new-conversation route starts (`bb.child_model`, or the route's model), with the route of each Looptender lane `lanes spawn` or the supervisor starts (after v0.6.0), and with the lanes on record when `bb.children.record_models` is on. |
| entry | `provider` and `model` as the routes name them; `effort` lists the allowed levels, and leaving it out allows every level. At most 32 entries a role, none repeated. |

A role you leave out is not constrained; a section with neither is refused. Nothing ranks models: "a lane is never stronger than its coordinator" is what you list. A route that states no model, or no effort where an entry restricts effort (a BB route that inherits its thread's choice, say), is reported as not compared rather than guessed. The revision is a short hash of the section, computed when read and stored nowhere, so this adds no runtime file.

- `status` prints a `model policy:` line naming the label and revision, the route the loop is on with its verdict, and every route outside the policy or not compared; with lanes on record, a `lanes vs policy:` line counts them inside, outside and not compared (no model reported, or no effort where an entry restricts effort). While the loop is on a route that is no longer in its list, the line says so and `currentNotInList` names it. `status --json` has `modelPolicy`: `label`, `revision`, `currentNotInList`, `routes` (`id`, `role`, `provider`, `model`, `effort`, `disabled`, `current`, `verdict`: `inside`, `outside`, `not_stated` or `unconstrained`) and `lanesOnRecord` (`checkedAt`, `inside`, `outside`, `notStated`, `byOutside`).
- `doctor` adds `model_policy` (ok), a `model_policy.outside.<route>` warning for each route outside it (`<route>.lanes` for successor lanes), and `model_policy.unstated.<route>` (unavailable) for each route it cannot compare.
- The commands that choose a model refuse, before writing anything, a choice the policy does not allow, and name what it does allow. Edit the policy first if the choice is intended.
  - `init --model-policy FILE` writes the section from a file holding `label`, `loop` and `lanes` as above, and refuses a first route (`--model`), a `--fallback`, a standard-list route or a new conversation (`--new-thread-model`, `--new-thread-reasoning`) outside it. The wizard asks for the same file (blank for none) unless `--model-policy` is given, and stops before writing anything if the file cannot be read or holds an invalid section. `init --succeeds`, and the BB plugin's and the panel's Continue setups, which use it, carry the continued loop's policy over unchanged and say so in the preview; a new loop outside the carried policy is refused like any other, and the refusal names `--model-policy FILE` (replace it) and `--no-model-policy` (decline it). The Continue forms have no control to replace or decline it; use `init` from a terminal for that. `init --json` reports the section as `modelPolicy`: `label`, `revision`, `source` (`named` or `inherited`) and `from`.
  - `transfer preview` and `transfer apply` with `--allow-provider-change` check the destination provider, model and reasoning against `loop`; the preview reports a `model_policy` check, and apply refuses. A move that keeps the labels is not checked, and `transfer recover` finishes a recorded move without checking.
  - `transfer replace-children --model` checks the successor lanes, on the loop's provider, against `lanes`, also with `--dry-run`.
  - `fallbacks add` checks the new route against `loop`, and its successor lanes against `lanes`; `fallbacks arm` uses it. `routes add --loop` already points to `fallbacks add`.
  - `routes on`, and a route editor change in the panel, refuse to switch on a route of the loop's own list that `loop` does not allow (or whose successor lanes `lanes` does not allow). A change to the standard list (`routes add`, `routes on`, a route editor change) is refused when it would switch on such a route for any registered loop that follows the list; the refusal names the loop, and `loop.routes_allow` can leave the route out for that loop instead. `routes follow-standard` is refused when the standard list would bring such a route into the loop. Moving, removing and switching off are not checked: they switch nothing on.
  - [`lanes spawn`](native-lanes.md#spawn) checks the lane's route against `lanes`, and so does the supervisor when it starts a requested lane (after v0.6.0). A lane a person starts from Studio is not checked.
  - A model or effort that is not stated is not compared, so it is not refused; `status` and `doctor` report it. Routes already outside the policy that the change does not touch do not block it.
  - Not checked: a hand-edited configuration, fallbacks file or standard list. `doctor` reports these.
- With [`prompt_goal`](goals.md), every full wake of a loop whose policy lists `lanes` entries carries them in the goal context as `"modelPolicy": {"label", "revision", "lanes": [{"provider", "model", "effort"}]}`, with one fixed line before the context asking the coordinator to start each lane on a listed provider, model and effort. For BB lanes, which looptender does not start, the coordinator is the one who can keep to the list; nothing checks that it did, beyond the `status` count of lanes on record. The `loop` entries are not sent. A loop with no policy, or with `loop` entries only, sends the same wake byte for byte as before; so do the short unchanged-goal line and a wake without `prompt_goal`. The line is part of the goal context, not of the [wake policy](setup.md) wording, so no policy wording version was added and saved prompt files are unchanged.
- A loop already on a route outside the policy stays there; change the route or the policy yourself. Configured values are not proof of the model that served a turn. A build from before this key refuses a configuration that sets it.

## errors

| Field | Default | Meaning |
| --- | --- | --- |
| `max_reprompts` | `3` | Re-prompt attempts, delivered or not, allowed while the session stays in error, before the loop waits for a person. An error with [a code Looptender does not know](operations.md#an-error-looptender-does-not-know) gets one of its own, after `backoff` (unreleased). In v0.2.0 it is also the cap on [rejected takeover briefs](operations.md#rejected-takeover-briefs) per fallback, and on rejected switch-back briefs. |
| `backoff` | `10m` | Minimum gap between re-prompt attempts, and between handoff briefs to a fallback that rejected one. |
| `failover_on` | `[rate_limit]` | Error classes that may trigger a handoff: `rate_limit`, `auth`, `overloaded`, or `network`. `unknown` is not allowed. `restricted` and `refused` are rejected: a provider restriction or a refusal is not a limit. |
| `wait_if_reset_within` | `30m` | When the provider reports a limit reset this soon, wait instead of handing off. After that reset the same route is tried again before any other (unreleased). |
| `report_wait_after` | `6h` | v0.2.0. When a limit is being waited out with no handoff possible and its reported reset is further away than this, send one `limit_wait` report for that wait. Unreleased: with no reported reset, the same report goes out once the wait has lasted this long. A shorter wait with no usable route is [told once at its start](operations.md#told-at-once-when-no-route-is-left) (unreleased). The loop is not held and no decision changes. There is no off value: leaving it out or setting `0` uses the default. To receive nothing, give `report.events` an explicit list without `limit_wait`. See [a long limit wait](operations.md#a-long-limit-wait-with-no-way-out). |

The re-prompt budget resets when the session is seen idle, or when it is active and the Git fingerprint changes; seeing it active is not enough, because a re-prompt itself makes it active. An `auth` error goes to awaiting user unless a handoff happens, because retrying cannot fix it. A `restricted` error (the provider denied permission: HTTP 403 or a permission code) or a `refused` error (the model or provider declined the turn: a refusal or a policy block reported in a structured field) is never handed off, whatever `failover_on` lists. A restricted turn goes to awaiting user at once, and a `resume` asks for exactly one more try. A refused turn is continued in the same session with a plain continue, spaced 1, 2 and 5 minutes and then every 10, outside `max_reprompts` and within the loop-wide limits, until [`refusal.ask_after`](#refusal) refusals in a row ask a person. Earlier versions classed HTTP 403 and permission codes as `auth`, so a loop with `auth` in `failover_on` could move to another account on them; it no longer does. See [a refused or restricted turn](operations.md#a-refused-or-restricted-turn). For a class listed in `failover_on`, a reported reset time is honored: the loop waits for the reset instead of spending re-prompts when no fallback is available. For other classes the reset time is ignored. `failover_on: []` turns handoff off.

## refusal

How a loop handles a run of [refused turns](operations.md#a-refused-turn-is-continued). A refused turn is always continued in the same session with spacing that grows to 10 minutes; these settings only decide when a person is asked.

| Field | Default | Meaning |
| --- | --- | --- |
| `ask_after` | `10` | After this many refused turns in a row with no turn that recovered, stop continuing, hold this loop and raise a question for a person. `0` never asks; at most `1000`. |

```yaml
loop:
  refusal:
    ask_after: 10
```

## Validation and defaults

- Durations use Go syntax such as `90s`, `10m`, or `4h`.
- `stall_after` and `min_wake_interval` must be at least `1m`. `daemon.interval` must be at least `10s`, and `daemon.control_poll` at least `100ms`.
- A zero or omitted number means its default. `max_reprompts: 0` means 3, not zero.
- A window span whose start equals its end is rejected.
- The BB CLI is given 30 seconds per call.

## network

The connectivity check made before an idle wake (from v0.6.0), an error re-prompt, a handoff, a stall nudge and fallback probes, among the situations listed under network outages. See [network outages](operations.md#network-outages).

Where only some hosts can be reached (a virtual machine or container with an allow list, a filtering proxy), the default target usually cannot be, and the loop waits without sending anything. Set `url` to a host that can be reached, such as your provider's API host. `init --network-url URL` writes it for a new loop, and `init --no-network-check` writes `check: "off"` (both after v0.6.0, not in a release yet). After v0.6.0, `init` [says so at setup](operations.md#network-outages) when the check does not pass.

| Field | Default | Meaning |
| --- | --- | --- |
| `check` | `on` | `off` disables the check; nothing is gated. Quote the value, since YAML reads bare `on` and `off` as booleans. |
| `url` | none | An `http` or `https` URL with a host that answers a GET itself when the network is up. Any status counts except a redirect or `511`; redirects are not followed. Each check opens a new connection. With neither `url` nor `command`, the `LOOPTENDER_NET_PROBE` (a shell command line) and `LOOPTENDER_NET_PROBE_URL` [variables](#environment-variables) apply, then `https://api.github.com/zen`. |
| `command` | none | An argv whose exit 0 means online. Set this or `url`, not both. |
| `timeout` | `8s` | Between `1s` and `30s`. It applies to every kind of check. |
| `verify_after` | `1h` | Once the check has failed this long, ask the provider directly with one probe and attempt a `network_wait` report; then again after twice as long each time, up to a week. If the probe passes or is refused with `rate_limit` or `overloaded`, the check is set aside for that outage. At least `1m`. |

## report, yield, daemon

See [operations.md](operations.md).

| Field | Default |
| --- | --- |
| `report.url_env`, `report.secret_env` | `LOOPTENDER_WEBHOOK_URL`, `LOOPTENDER_WEBHOOK_SECRET`; each is also read under its [earlier name](#environment-variables). With `format: telegram`, defaults to `LOOPTENDER_TELEGRAM_API_URL` (optional, defaults to `https://api.telegram.org`) and `LOOPTENDER_TELEGRAM_BOT_TOKEN` (or the paired `token.env` from `telegram setup`). |
| `report.secret_file` | none |
| `report.source` | the loop name for the generic webhook (`standard`, `text`), where it is the sender. None for `ntfy`, `slack`, `discord`, `pushover` and `bb-push`, which show it as the device label: without it they send no device line, and Looptender never fills in the host name (an [away mode](away-mode.md) notice is the exception). |
| `report.scheme` | `standard-webhooks` (or `bearer`, required/default for `ntfy`; `telegram-bot` when `format: telegram`) |
| `report.format` | `standard` (or `text`; since v0.5.0 `bb-push` selects the [explicit BB reporter](#bb-push-reporter-unreleased-source); since v0.3.0 `pushover` uses the [phone notification preset](#pushover-notification-preset), `discord` uses the [incoming webhook preset](#discord-notification-preset), `slack` uses the [incoming webhook preset](#slack-notification-preset), `ntfy` uses the [bounded phone notification preset](#ntfy-notification-preset), `sessionpipe` requires `scheme: bearer` — see [Sessionpipe setup and report-only authentication resume](sessionpipe.md), and `telegram` defaults to `scheme: telegram-bot` — see [Telegram remote channel](telegram.md)) |
| `report.events` | `handoff, switch_back, timing, degraded, recovered, await_user, limit_wait, network_wait, child_error, child_recovery, refusal_streak, peer_overdue, model_switch, complete, stop, error` (`model_switch`, unreleased, is sent when a [timed model switch](operations.md#a-model-for-a-while) changes state; the `complete` event requires v0.1.3 or newer; `limit_wait`, `network_wait`, `child_error` and `child_recovery` are v0.2.0; `child_recovery` is sent only by a loop with `bb.children.retry_errored`; `timing` reports applied steps and failures; `refusal_streak` is sent when a streak of refused turns reaches 3, 10 and every 10 after; `peer_overdue` notifies once per overdue episode when a live peer check detects a stopped registered loop via shared `inbox.jsonl`; `check_gap`, also v0.2.0, is not a default and must be named) |
| `report.timeout` | `20s` |
| `yield.busy_command`, `yield.timeout` | required, `10s` |
| `daemon.interval`, `daemon.control_poll` | `5m`, `2s` |
| `daemon.adopt_installed_build` | not set: a running daemon moves, after a check, to a new build installed at the path it was started from by moving a link (its path now leads to another file path); `true` also adopts a file written over in place; `false` never (macOS and Linux; see [a running daemon moves to the installed build](operations.md#a-running-daemon-moves-to-the-installed-build)) |
| `tick_timeout` | `3m`, or `probe.timeout` plus `90s` when that is longer. A check ends within this plus 90 seconds. Minimum `2m40s`; the connectivity check needs `network.timeout` more than that to have its full time; with fallbacks an explicit value must be at least `probe.timeout` plus `90s`. See [check time budget](operations.md#check-time-budget) |

## Environment variables

Every variable has two names: `LOOPTENDER_X`, and `KEEPGOING_X`, its name before the tool was renamed. The earlier names keep working; nothing needs to change in an existing setup. Releases up to v0.2.0 read only the `KEEPGOING_` names.

Variables you set:

| Variable | Earlier name | What it does |
|---|---|---|
| `LOOPTENDER_SESSION_DIR` | `KEEPGOING_SESSION_DIR` | The directory for [session claims](operations.md#one-loop-per-session), in place of the default. |
| `LOOPTENDER_REGISTRY_DIR` | `KEEPGOING_REGISTRY_DIR` | The [loop registry](local-clients.md) to use when no `--directory` is given. |
| `LOOPTENDER_ROUTES_FILE` | `KEEPGOING_ROUTES_FILE` | The [standard route list](routes.md), in place of the default. |
| `LOOPTENDER_CORTEX_ROOT` | `KEEPGOING_CORTEX_ROOT` | The [Cortex root](project-work.md#where-cortex-lives) (an absolute path), in place of the one the resolution order picks. |
| `LOOPTENDER_PANEL_OPENER` | `KEEPGOING_PANEL_OPENER` | A program that opens the [panel](dock.md)'s page, in place of the default browser. |
| `LOOPTENDER_NET_PROBE` | `KEEPGOING_NET_PROBE` | A shell command line whose exit 0 means [online](operations.md#network-outages). |
| `LOOPTENDER_NET_PROBE_URL` | `KEEPGOING_NET_PROBE_URL` | An address that must answer for the network to count as up. |
| `LOOPTENDER_WEBHOOK_URL` | `KEEPGOING_WEBHOOK_URL` | Where reports are sent, when `report.url_env` is not set. |
| `LOOPTENDER_WEBHOOK_SECRET` | `KEEPGOING_WEBHOOK_SECRET` | The reports' secret, when `report.secret_env` is not set. |

When only one name is set, it is read. When both are set:

- **The four that name a place** (`SESSION_DIR`, `REGISTRY_DIR`, `ROUTES_FILE`, `CORTEX_ROOT`) must agree. Set to different places, they are refused, and the message names both variables: a command that honoured one and a command that honoured the other would work in different places without saying so. Until one is unset, a check acts on nothing (a requested stop still goes ahead), registry commands refuse, and the standard route list reads as unusable (`named_twice`). Two spellings of the same path are the same place.
- **The others**: the `LOOPTENDER_` name is used, and `doctor` warns that the two differ.

`doctor` also lists the earlier names in use (`environment.earlier_names`). It never prints a variable's value.

The webhook pair is read from the environment first and then from `report.secret_file`, as before; in each, the `LOOPTENDER_` name comes first. This applies only to the default names: a name you give in `report.url_env` or `report.secret_env` is read exactly as written, including a `KEEPGOING_` one.

Variables set for the commands you configure, each under both names with the same value, so a script written for either keeps working:

| Variable | Earlier name | Set for | Value |
|---|---|---|---|
| `LOOPTENDER_MODE` | `KEEPGOING_MODE` | `process.resume_command` | `auto` or `queue` |
| `LOOPTENDER_PROBE_TIER` | `KEEPGOING_PROBE_TIER` | a probe command | `scheduled`, `exact` or `manual` |
| `LOOPTENDER_PROBE_MODEL` | `KEEPGOING_PROBE_MODEL` | a probe command | the model to check |
| `LOOPTENDER_CANDIDATE` | `KEEPGOING_CANDIDATE` | a probe command | the fallback's `id` |

**Going back to v0.2.0 or earlier:** those releases read only the `KEEPGOING_` names. Before going back, set any variable you gave only its `LOOPTENDER_` name under its `KEEPGOING_` name as well, and have your resume and probe commands read the `KEEPGOING_` names.

## Per-user directories

Some files belong to you and to no single loop. They are kept in one directory under the user configuration directory and one under the user state directory:

| | Configuration directory | State directory |
|---|---|---|
| Linux | `$XDG_CONFIG_HOME` or `~/.config` | `$XDG_STATE_HOME` or `~/.local/state` |
| macOS | `~/Library/Application Support` | the same |
| Windows | `%AppData%` | `%LOCALAPPDATA%` |
| Holds | `registry/` (the [loop registry](local-clients.md)), `routes.yaml` (the [standard route list](routes.md)), `loops/<name>` (where [`init`](setup.md) puts a new loop) | `sessions/` ([session claims](operations.md#one-loop-per-session)), `panel/` (the [panel](dock.md)'s runtime files), `messages/` ([messages between loops](operations.md#messages-between-loops): the allowed pairs and each loop's mailbox) |

**What the directory is called.** On a computer that has never run the tool it is `looptender`: `~/.config/looptender` and `~/.local/state/looptender` on Linux. On a computer where the tool already keeps files of this kind in a directory named `keepgoing`, its earlier name, the name `keepgoing` is kept for both places, and nothing is moved or copied. An existing setup keeps every file where it is, and a release from before the rename still finds them.

**What decides the name, and what does not.**

- *Decides:* one of the tool's own entries in a directory named `keepgoing` under the configuration directory or the state directory: `registry/`, `routes.yaml`, `loops/`, `sessions/` or `panel/`. One is enough, in either place: session claims in `~/.local/state/keepgoing/sessions` keep the registry in `~/.config/keepgoing/registry`. A place that cannot be inspected counts as having one.
- *Does not decide:* anything else in a directory named `keepgoing`. A loop's `state_dir`, its configuration file, a secrets file or a log that you keep in `~/.local/state/keepgoing/…` or `~/.config/keepgoing/…` changes nothing, whether it was there before or appears later. Nor does a directory named `looptender`.
- *The exceptions, both left by [`keepgoing migrate`](#moving-to-looptender-keepgoing-migrate):* a place where `keepgoing` is only a link to the `looptender` directory beside it counts as `looptender`; and while a move is between its steps in a place, `looptender` is in use.
- Otherwise both are named `looptender`.

When the tool's own entries exist under both names, the `keepgoing` ones are used. A registry or a route list under `looptender` is then not read: a loop registered only there is not listed, and a route list there is not followed. `doctor` warns (`user.directory`) and names them. Nothing is removed for you, and either directory may also hold a loop's own files, so do not delete one to tidy up.

Where one name is a link to the other, in either direction, the two are one directory with one set of files and claims, and everything works as with a single name. `doctor` says so. A release from before the rename reaches the same files through such a link, and takes its session claims in the same files, so loops run by both releases do not act on one session at once there.

**When two commands can disagree, and what still holds.** Every command decides afresh from what is on disk and remembers nothing. Usually they all decide the same. They can differ in two cases:

- around the moment an entry of the earlier name first appears on a computer that was using `looptender`, which happens when a release from before the rename is run there (its `panel status`, which the menu calls, is enough);
- on Linux, when two commands are given different places: the decision reads both the configuration directory and the state directory, so a service started without the `XDG_CONFIG_HOME` its user's shell has can decide differently until an entry under the state directory settles it.

What holds through both: **a session is never acted on at once by two loops run by this release or later.** Before a check acts on a session it takes that session's claim under the name it decided on, and then looks for a live claim on the same session under the other name. If there is one, the check gives way and sends nothing, exactly as when the claim is under the same name. The records of which loops supervise a session are read under both names too, so `enable` and `start` still refuse a second loop on a session, and `status` still names the holder.

What does not hold:

- A loop run by a release from before the rename takes its claim under `keepgoing` and looks nowhere else. On a computer that uses `looptender`, such a loop and a loop run by this release can act on one session at once. Do not run both kinds on one session there; going back, below, puts every claim in one place.
- The registry and the standard route list are read under the name in use only, as above.
- A panel server keeps the directory it was started in. `keepgoing panel` opens a panel that is already running under the other name and does not start a second one, and `keepgoing panel stop` stops the panel under each name.

`doctor` says which name is in use and why (`user.directory`), with or without a readable configuration.

The rule covers only these default places. A loop's own files are wherever its configuration puts them (`state_dir`, the path given to `-c`), services and registry entries record full paths, and `--directory`, `--panel-directory` and the [environment variables](#environment-variables) name a place outright. None of those is affected by the name, and none of them is moved.

### Moving to looptender: `keepgoing migrate`

Nothing is ever moved for you. `keepgoing migrate` is the one command that moves the per-user directories to the new name, and only when you ask:

```sh
keepgoing migrate                  # say what would be moved; change nothing
keepgoing migrate --apply          # move
keepgoing migrate --undo           # say what moving back would do; change nothing
keepgoing migrate --undo --apply   # move back
```

`--json` prints the same as versioned JSON: each place with its `status` and `action`, the `refusals`, and an `outcome` of `nothing_to_do`, `ready`, `refused`, `done` or `failed`. The command exits 0 unless it is refused or fails.

**What it does.** In the configuration directory and then in the state directory (one place on macOS), it renames `keepgoing` to `looptender` and leaves `keepgoing` as a link to it. On Linux and macOS the two names are swapped in one step, so no other program ever finds `keepgoing` missing; elsewhere, or on a file system that cannot, it renames and then links. Then it rewrites the loop registry's references to loops kept inside the moved directory, because the registry records where each loop's files resolve to; a reference is recognised whatever spelling its path has (through a link, `/var` against `/private/var`, a dotfiles directory). It edits no other file: a loop's own configuration that names `…/keepgoing/…`, a service, a scheduler entry and a script all keep working through the link. Keep the link for as long as anything names the earlier path. A loop's own files kept in a `keepgoing` directory move with it, and are reached through the link the same way. A loop already registered stays registered: with this release, `registry add` through the earlier path returns its existing ID once the loop's state directory exists. (v0.2.0's `registry add` refuses it as a runtime directory registered through another config.)

**When it refuses.** It moves nothing, and says why, while anything is using the directories or any loop it can find is running:

- a lock inside a directory to be moved is held: a session claim (a check is running), the panel (`keepgoing panel stop` ends it), a registry edit, a route list edit (`routes.lock`), or the check or daemon of a loop kept there;
- a loop named in the registry or in the session claim records, wherever its files are, is being checked or has a daemon running;
- a loop kept inside has an installed service, whose record names its files by their full path: remove the service, move, and install it again;
- directories of both names exist, or `keepgoing` is a file or a link to somewhere else;
- a link cannot be made (on Windows that needs Developer Mode or an elevated prompt): without the link an earlier release would not find the files. The preview says so too.

On Linux and macOS, the locks it finds free are held until the directories have moved, so no check, daemon, panel or registry edit of a loop it found can start meanwhile; one that tries is turned away and runs at its next tick. On Windows an open file keeps its directory from being renamed, so the locks are only looked at there. Lock files are only the tool's own, by name; a `._…` file, which macOS writes beside files on FAT, exFAT and some network volumes, is never one. A lock that cannot be tried within a few seconds, as on some such volumes, is taken to be in use, and the move is refused, naming it.

**On Windows, `keepgoing` is missing for a moment.** Windows has no call that swaps two names in one step, so each place is renamed and then linked, and between the two `keepgoing` is not there. This release then uses `looptender`, where the files are. A check that starts in that moment and whose configuration file is under `keepgoing` cannot open it: it stops with `config: open …: no such file or directory` (exit 2), records nothing, and the next check runs normally. A release from before the rename run in that moment may create `keepgoing` again; the move then stops, saying where the files are and how to finish.

It finds running loops by their locks, so it cannot see a loop that is in no registry, has never claimed a session and keeps its files elsewhere; such a loop does not use these directories between checks. Stop your loops' daemons and schedulers before moving, and start them again after.

**If it stops halfway.** Each place is moved in steps (a marker file, then the swap, or the rename and the link), the configuration directory first, and a move back goes through the state directory first. Stopped at any point, the registry and the standard route list are under the name in use, and the session claims and the panel's files are found under either name: a place already moved is reached through its link, and while a place is between its steps `looptender` is in use. If the second place fails, the run says which place was moved and why the other was not. Run the same command again to finish: every run rewrites the registry references that are still left, so a run that stopped after moving and before rewriting (killed, or the registry busy) is finished by the next, and a run that finds everything done clears the marker. If another command, such as a release from before the rename, creates `keepgoing` again in the instant it is absent (possible only where the names are not swapped in one step), or something appears at the other name before a rename, nothing is renamed over it and no link can be left: the command says where the files are and how to finish, and `doctor` reports both names.

**Undo.** `--undo --apply` moves back every place where `keepgoing` is a link to the `looptender` directory beside it, whoever made the link, and rewrites the registry back, under the same refusals and one more: it refuses, changing nothing, while a loop's configuration names a path under `looptender` by its full path, because that path would not exist afterwards and the loop's state would be left behind. It looks at the configurations inside the directories and wherever the registry and the session records say a loop is configured, and lists each file and path. It cannot see a loop that is in no registry, has never been checked, and is configured outside both directories; check such a loop's paths yourself before moving back. Every loop `init` creates after the move names such a path, and so does every loop on a computer that started on `looptender`. Change those paths to `keepgoing` ones or relative ones first, or keep the directories as they are. A place that was never moved (no link) is left alone.

**Going back to v0.2.0 or earlier.** Those releases know only `keepgoing`.

- On a computer where the `keepgoing` directories are in use, there is nothing to do.
- On a computer moved with `keepgoing migrate`, there is nothing to do either: an earlier release reaches every file through the link, reads the rewritten registry, and takes its claims in the same files. (`keepgoing migrate --undo --apply` also puts everything back.)
- On a computer that uses `looptender`, an earlier release does not find the registry, the standard route list or the session claims, and it creates `keepgoing` ones as soon as it runs (its panel, which the menu polls, and `init` do so even if you only meant to look). Loops still run, because their configuration and state paths are explicit. Before running an earlier release, stop the daemons and the panel, wait for any check to end, and do one of these in the configuration directory and in the state directory:
  - **Link.** Where no `keepgoing` directory exists, make `keepgoing` a link to `looptender` (`ln -s looptender keepgoing`, run in that directory), as `keepgoing migrate` leaves it. Nothing moves, every recorded path stays valid, both releases reach the same files, and this release keeps using `looptender`.
  - **Move the tool's entries.** Otherwise, move only `registry/`, `routes.yaml`, `sessions/` and `panel/` from `looptender` into `keepgoing` (create it if it is not there). Leave `looptender/loops/` where it is: the loops `init` created there are named by full path in their own configuration (`state_dir`), in the registry and in any installed service, and moving them would break all three.

  Either way both releases then find the same files.
- Setting `KEEPGOING_SESSION_DIR`, `KEEPGOING_REGISTRY_DIR` and `KEEPGOING_ROUTES_FILE` is not a way back: they do not cover the panel's directory or `init`, and services and the menu do not inherit variables from your shell.

## Tick output

Each tick prints one JSON line:

```json
{"at":"2026-11-09T12:00:00Z","loop":"example-loop","target":"primary","control":"enabled","state":"error","errorClass":"rate_limit","action":"handoff","reason":"error: rate_limit","window":"no window configured","handoff":{"from":"primary","to":"codex-thread","reason":"rate_limit","tried":["codex-thread"]}}
```

`action` is one of `none`, `wake`, `nudge`, `reprompt`, `await_user`, `stop`, `handoff`, or `switch_back`. Optional fields include `resetsAt`, `redundancy`, `probes`, `yielded`, `dryRun`, `warnings`, `outcome` (`succeeded`, `failed` or `dry_run`; absent when the check could not be recorded) and `missingWorktrees`. A probe entry with `skipped` produced no result. With `--dry-run`, the tick decides and records but sends nothing and runs no probes.

### Assignment lifecycle

`loop.assignment_lifecycle: true` opts a BB coordinator into explicit assignment reviews,
handoff imports/acknowledgements and an explicit `await-user` contradiction check. Default
is false. A current private goal and existing BB ownership are required before writing.
Older strict readers reject this key, so verify associated instances before activation.
No new ordinary queries, automatic lane actions or hold clearing occur. See the full
[initial review and handoff workflow](assignments.md), limits and remaining acceptance.

### Independent assignment coordination

`loop.assignment_coordination: {enabled: true, max_evidence_age: 30m}` requires
`assignment_lifecycle: true` and a BB primary. Default absent/disabled preserves existing
supervision/query behavior. Evidence age defaults to 30m and is bounded to 1m–24h;
expiry withholds the exception without clearing holds or discarding work. Explicit
`assignment ready` and `assignment reconcile-wake` govern one durable batch grant.
See the [complete workflow and failure limits](assignments.md#opt-in-coordinator-wake-for-independent-work).
One optional pre-send structured child scan is bounded to 20s within existing reserves;
no additional wake cadence, automatic dispatch or new route is enabled.

### Whole-objective completion review

`loop.assignment_completion: true` separately opts a BB loop with
`assignment_lifecycle: true` into the explicit `complete --review-file` safeguard.
Default false preserves prior completion/query behavior. Strict older readers
refuse the new key; no existing record is migrated. The typed declaration binds
the current goal and assignment revisions and explicitly attests whole-objective
completion, including zero-child objectives. It is not inferred authorization or
proof of acceptance. See [completion review](assignments.md#whole-objective-completion-review)
for query bounds, historical completed-lane absence and hold/source checks.

## ntfy notification preset

`format: ntfy` (v0.3.0) uses ntfy's [plain-text publishing API](https://docs.ntfy.sh/publish/). Choose your own topic and credential; looptender does not create an account or configure topic access.

```yaml
  report:
    format: ntfy
    source: example-device
    events: [await_user, error, complete, stop]
```

Set `LOOPTENDER_NTFY_URL` to a full HTTPS topic URL (for example `https://example.com/example-topic`) and `LOOPTENDER_NTFY_TOKEN` to your bearer access token through the environment or existing private `report.secret_file`. Never commit the token or a private topic URL. Custom `url_env` and `secret_env` names are supported. The scheme defaults to and requires `bearer`. Anonymous publishing is not supported by this preset. Topic paths are limited to one 1–64 character ASCII letter/digit/underscore/hyphen name; credentials in the URL, encoded path aliases, queries and fragments are refused. HTTP is allowed only for local loopback fixtures.

The UTF-8 body contains the loop label, configured source/device label (left out when `source` is unset) and an allowlisted event name. Labels are bounded to 120 characters with control/format characters removed; choose labels you intend to disclose. Unknown event names become `unknown`. An [away mode](away-mode.md) notice adds one `Summary:` line with its fixed away text (level, end, counts; no project, loop name or away id), bounded to 400 characters. Otherwise event text, arbitrary data, task content, transcripts, paths and account details are not copied into the preset. There are no click/action/attachment headers or inbound controls.

Every selected event makes one attempt, without redirects or automatic retry after an uncertain result. Existing delivery history records HTTP acceptance/rejection or transport failure with receipt still unverified; it never retains the topic, token or response body. HTTP acceptance does not establish notification delivery to a phone. Bearer authentication does not establish subscriber privacy: configure the topic's access controls at your ntfy service. Local stand-in tests are the current evidence; live delivery remains unverified.


## Slack notification preset

`format: slack` (v0.3.0) uses an existing [Slack incoming webhook](https://docs.slack.dev/messaging/sending-messages-using-incoming-webhooks/). The person creates and authorizes the webhook separately; looptender never creates an app or chooses a channel.

```yaml
  report:
    format: slack
    source: example-device
    events: [await_user, error, complete, stop]
```

The default scheme is `slack-webhook`, valid only with this format. Set `LOOPTENDER_SLACK_WEBHOOK_URL` in the environment or an existing private `report.secret_file` (a dotenv file). `url_env` can select another variable. The URL is the credential: do not put it in configuration, command arguments, logs or committed files. Omit `secret_env`; there is no separate signing key or bearer token. Only HTTPS `hooks.slack.com` and `hooks.slack-gov.com` incoming `/services/…/…/…` URLs are accepted, with no port, userinfo, encoded path, query or fragment. Loopback HTTP is available for local fixtures.

The payload contains a constant fallback and one [plain-text section](https://docs.slack.dev/reference/block-kit/composition-objects/text-object/) with bounded loop label, configured source/device label and allowlisted event name, plus the same `Summary:` line as ntfy for an away mode notice. Each label is limited to 120 characters with control/format characters removed. Labels are never interpreted as `mrkdwn`; no arbitrary report text/data, attachments, interactive controls, channel overrides or private transcripts are included. Choose labels intended for the channel's members. Link/media unfurling is disabled.

Every selected event makes one POST without redirects. An attempted send that fails or loses its delivery-history write stops episode retries; setup failures retain their existing retry behavior. A crash before episode-state publication is outside this guarantee. The bounded successful reply must be HTTP 200 with `ok`; malformed success responses remain protocol failures, without retaining their body. Delivery history contains only status/evidence and always marks receipt unverified. HTTP acceptance is not proof that a phone received an alert. Local fixtures are the evidence; live Slack and phone delivery remain unverified.


## Discord notification preset

`format: discord` (v0.3.0) sends to an existing ordinary-channel [incoming webhook](https://docs.discord.com/developers/resources/webhook#execute-webhook). Create and authorize it separately; looptender does not create webhooks, channels or accounts.

```yaml
  report:
    format: discord
    source: example-device
    events: [await_user, error, complete, stop]
```

The default, format-bound scheme is `discord-webhook`. Set `LOOPTENDER_DISCORD_WEBHOOK_URL` in the environment or an existing private dotenv `report.secret_file`; `url_env` can choose another variable. The URL contains the credential. Keep it out of configuration, command arguments, logs and committed files. Omit `secret_env`: no bearer token or signing key is sent.

Only HTTPS `discord.com/api/webhooks/{id}/{token}` and `/api/v10/webhooks/{id}/{token}` are accepted, with no production port, userinfo, query, fragment or encoded path. The webhook ID must be a nonzero canonical unsigned 64-bit decimal. Requests pin API v10 and add only `wait=true`, since Discord's default can omit an error for an unsaved message. Loopback HTTP is available for fixtures. No thread selection or creation is supplied: forum/media webhooks requiring a thread are unsupported; errors never cause automatic channel creation or unarchiving.

Content contains bounded configured loop/device labels and an allowlisted event name, plus the same `Summary:` line as ntfy for an away mode notice. Labels use the same 120-character/control-removal rules as ntfy, with Markdown punctuation escaped. `allowed_mentions.parse` is explicitly empty, embeds are suppressed, and text-to-speech is false. There are no files, components, polls, identity overrides, arbitrary report text/data, or inbound controls. Choose labels intended for the destination channel's members.

Every selected event makes one POST without redirects. Attempted failures, including rate limits and accepted sends whose history cannot be saved, prevent episode retry; setup failures retain their prior behavior. A crash before episode-state publication remains outside this guarantee. A successful acknowledgement must be HTTP200 with a bounded JSON message containing a canonical message ID and the selected webhook ID. Malformed/truncated/oversized replies and204 remain unverified failures. Returned message bodies and identities are not retained in delivery history. Message acknowledgement is not human or phone receipt; live Discord delivery remains unverified. See the [API version and client contract](https://docs.discord.com/developers/reference#api-versioning).


## Pushover notification preset

`format: pushover` (v0.3.0) uses an existing application token and one user/group key. Obtain and authorize these separately; looptender does not register applications or accounts. The format-bound scheme is `pushover`.

```yaml
  report:
    format: pushover
    events: [complete, error, limit_wait, child_error]
    source: example-device
```

Store `LOOPTENDER_PUSHOVER_APP_TOKEN` and `LOOPTENDER_PUSHOVER_USER_KEY` in the environment or an existing private dotenv `report.secret_file`. `secret_env` and `user_env` can choose alternative variable names; the latter is exclusive to this format. Both values must be 30 ASCII letters or digits. Comma-separated recipients are refused. A configured group key uses that group's existing membership. Never put key values in configuration, arguments or committed files.

The message is the ntfy body above, with the `Summary:` line for an away mode notice. The endpoint defaults to `https://api.pushover.net/1/messages.json`. `LOOPTENDER_PUSHOVER_API_URL` (or a variable selected by `url_env`) can select only that exact production endpoint or loopback HTTP for fixtures. No production port, credentials, query, fragment or encoded path is accepted. Credentials are added to the form POST only at send time; `report test --dry-run` prints just the bounded notification content. There are no bearer or signing headers.

Only cleaned loop/device labels and an allowlisted event are sent. Free-form event text/data is excluded. Normal priority and default recipient settings apply; no emergency retries, callbacks, attachments, HTML, supplementary URLs or device overrides are supplied. This is not an end-to-end encrypted payload.

Every selected event makes one POST without redirects. Attempted failures and accepted POSTs whose history cannot be saved retain no-retry evidence across subsequent checks; setup failures retain their existing semantics. A crash before episode-state publication remains outside the durable guarantee. Unlike the API's optional retry advice for temporary errors, this preset does not automatically repeat uncertain sends. Acknowledgement requires HTTP200 and a bounded complete JSON object with one exact non-null numeric `status: 1`; unknown fields are not retained. API acknowledgement means queued, not phone or human receipt. No live delivery is verified. See the [official Pushover API contract](https://pushover.net/api).

## Usage collection (v0.4.0)

`loop.usage_collection: true` opts existing primary BB checks into bounded Codex
token metadata collection. Default: false. Requires the matching BB plugin's
`usage-events` bridge; an older/missing plugin records unavailable, with no log
fallback. See [scope, limits and freshness](design/usage-measurement.md#automatic-collection-opt-in).
It does not change routes, models, controls, Accounts polling or subscription quota. Saved account quota has its own, separate default in v0.4.0 ([usage kept current by default](accounts.md#usage-kept-current-by-default)); it is a device setting, not a key of this file.

<a id="sessionpipe-pending-reports-unreleased"></a>

### Sessionpipe pending reports

In v0.5.0.

`loop.report.delivery: pending` is an opt-in Darwin/Linux-only one-slot journal
for Sessionpipe bearer reporting. Omission preserves best effort. It supports
only physically present valid existing streams and a physically present ready
gate; no virgin initialization, downgrade or discard. An occupied slot refuses
newer reports. Recovery requires an explicit ownership-checked `report flush`,
a qualified retained receiver and the [recovery limits](sessionpipe.md#pending-report-recovery-source-only).
This setting does not certify receiver retention, start a worker or release a
loop hold. Only durably published authentication/protocol blocks survive restart;
a response whose block publication failed can remain an unknown attempt.

<a id="bb-push-reporter-unreleased-source"></a>

## BB push reporter

In v0.5.0.

An explicit `format: bb-push` selects the existing installed BB push plugin as
this loop's **single** report destination. It replaces a webhook selection; it
does not fan out or install/register anything. Existing configurations keep their
old defaults and behavior. Upgrade the executable before selecting this format;
older binaries reject its fields rather than silently migrating a route.

```yaml
loop:
  adapter: bb
  bb: {thread: thr_example, cli: /opt/example/bin/bb}
  report:
    format: bb-push
    # scheme defaults to bb-push; HTTP credential fields are forbidden.
    source: Example device
    events: [await_user, child_error, complete]
    timeout: 10s
    bb_push:
      cli: /opt/example/bin/bb
      thread: thr_example
      project: proj_example
      environment: env_example
      host: host_example
```

Only these three events are supported and defaulted, plus `away`; `all` and
generic `error` are refused. `looptender afk` sends its start notice through every
BB push channel of the loops in scope whatever their `events` list says; the push
carries the level, the end time and a count of loops, and no project or loop name
([away mode](away-mode.md)). The recipient must match the configured primary BB thread. A report
about a fallback still navigates to that explicitly selected recipient. Before
each send, structured BB metadata must match its thread/project/environment/host
pins, and the thread must be neither archived nor deleted. An identity or transfer
change requires explicit configuration reconciliation; no automatic rebinding.
The pins are configured identity checks, not authentication of the physical host.

The absolute executable is resolved again before each invocation; a conflicting
inherited `BB_CLI` refuses. Caller identity, connection and credentials remain
inherited unchanged. One overall report timeout covers read-only thread metadata,
resolved preference lookup and send. Output is bounded; stderr is discarded.
No shell or command text from records is executed. The process leader is cancelled
on timeout and inherited output pipes have a two-second drain bound. This does
not guarantee termination of arbitrary wrapper descendants; their delivery may
remain unknown and is never automatically retried.

BB's manual send ignores thread levels, so this reporter first reads the resolved
level (including ancestor caps): `muted` suppresses all, `input-only` permits
needs-person and child-error reports, and `all` also permits completion. Missing
or malformed preferences refuse. **Preference/identity checks and send are not
atomic**; a concurrent change can race the send. BB's enabled-channel/plugin
settings still apply. Panel/menu toggles and browser opt-in do not control this
route. No channel switch, notification level or device registration is changed.

Payloads contain only the fixed event and bounded configured loop/device labels;
choose public-safe labels. Private notes, prompts, error details and Event.Data
are not sent. The pinned thread is the navigation target. CLI acknowledgment with
at least one accepted channel means `process_accepted`, with receipt still
`unverified`: it proves neither an OS banner, phone receipt nor human reading.
An empty, malformed, oversized or failed reply remains unconfirmed.

Existing callers own episodes: completion and needs-person holds persist before
delivery, pending input reserves in the existing send ledger, and child errors
reserve their existing bounded episode. BB-only manual `await-user` reports on
the first transition into the hold, not repeated commands. Suppressed/uncertain
reserved episodes are not replayed after unmute. New episodes can report again;
there is no global deduplication guarantee for arbitrary direct Reporter calls.
Before launch, this transport must save an unconfirmed attempt in the existing
delivery history. Failed persistence prevents send; uncertain subprocess outcomes
and failed result publication never retry. A crash can lose a notification; it
cannot justify repeating a reserved attempt. Loop holds/actions are unchanged.
Legacy HTTP history remains diagnostic-only and is not changed to this policy.

`report test`/webhook preview does not send through BB; this first slice uses only
existing admitted events. Source tests use fictional executables. Installed
adoption, Linux/Windows native qualification and real phone/OS receipt require
separate evidence; no live delivery is established by source fixtures.
