# A desktop in a smolvm machine

Give a [smolvm](https://github.com/smol-machines/smolvm) machine a graphical desktop that a program in the machine can drive and that you can watch and record from your computer. It is an addition to [Run Looptender inside a smolvm machine](smolvm-inside.md): the desktop belongs to the same user Looptender runs as, so an agent Looptender starts there finds the display.

**What it gives you.** A 1280 by 800 display with a window manager, a browser and a terminal, running in the machine with no window on your computer. A view of it from your computer that can look and not touch. A script that records it to an MP4 file. A script that moves the pointer and opens two windows, to show it works.

**What it does not give you.** It does not make an agent use the desktop. Looptender does not look at the desktop, drive it or record it: the scripts are an example you run. Whether your agent can drive a Linux desktop is up to the agent: see [What an agent needs](#what-an-agent-needs).

**What has been tried.** One run in one machine on one Mac on December 30, 2026, with smolvm 1.46.4, with scripted pointer movement and a stand-in for Claude Code. No real agent, key or sign-in was used in that run. [What was tested](#what-was-tested) lists it. On January 1, 2027, [a real agent used this desktop](whole-computer.md#a-real-agent-on-that-desktop), with Looptender on the Mac.

## Set it up

You need a machine prepared as in [Run Looptender inside a smolvm machine](smolvm-inside.md#set-it-up), and this repository's [`examples/smolvm-desktop`](../examples/smolvm-desktop) folder.

### 1. Create the machine with a published port and more memory

Add `-p 127.0.0.1:5901:5901` to the `create` command of that guide, and give the machine more memory for the browser:

```sh
smolvm machine create --name example-machine \
  --image debian:12 --cpus 4 --mem 4096 \
  --allow-host deb.debian.org --allow-host security.debian.org \
  -p 127.0.0.1:5901:5901 \
  -- sh -c 'until [ -x /usr/local/sbin/machine-init ]; do sleep 1; done; exec /usr/local/sbin/machine-init'

smolvm machine start --name example-machine
examples/smolvm-inside/prepare.sh example-machine ~/Downloads/keepgoing_0.6.0_linux_arm64/keepgoing
```

The port is for watching. Leave it out if you only record. For a machine that exists, stop it and run `smolvm machine update` with the same option.

### 2. Add the desktop

```sh
examples/smolvm-desktop/prepare-desktop.sh example-machine
```

It took 3 minutes 51 seconds in a new machine in the test, nearly all of it downloading packages, and 9 seconds when run again. In the machine it:

- installs Xvfb (the display), openbox (the window manager), Chromium, xterm, x11vnc (the view), xdotool (pointer and keyboard from a script) and FFmpeg (recording) with `apt-get`, when they are missing;
- installs three systemd user services, `desktop-display`, `desktop-windows` and `desktop-view`, and starts them for the machine's user, so the desktop comes back with the machine;
- sets `DISPLAY=:1` for that user's services, which is how a turn Looptender's service starts finds the desktop;
- writes a viewing password that only that user can read.

It refuses a machine that is not running or was not prepared with `prepare.sh`. The machine must be allowed to reach its package hosts the first time.

**What it does not do.** It starts no agent, creates no loop and puts no key or sign-in in the machine. It does not create, start, stop or change the machine, and it publishes no port.

### 3. Watch it

Read the password, then open the view. On a Mac, Screen Sharing opens it:

```sh
smolvm machine exec --name example-machine -- as-user cat .config/desktop/view-password
open vnc://127.0.0.1:5901
```

Any VNC viewer works with the address `127.0.0.1:5901`. The view is read-only: your pointer and keyboard do nothing in the machine, so watching cannot disturb what runs there.

### 4. Record it

```sh
examples/smolvm-desktop/record.sh example-machine 60 ~/Movies/example-machine.mp4
```

It records the number of seconds you give, from 1 to 3600, at 15 frames a second with the pointer drawn in, then copies the file to your computer. It refuses to write over a file that exists. The recording is made in the machine, so it does not need the view or the published port.

### 5. See it move

```sh
examples/smolvm-desktop/demo.sh example-machine
```

The pointer crosses the screen, a terminal and a browser window open, the pointer visits both, and both close. Run it while you watch or record. The browser shows a file in the machine and needs no network.

## Run a program on the desktop

A program started by the user's systemd services has `DISPLAY=:1` already. A command you run through `as-user` does not, because `as-user` starts from an empty environment. Set it:

```sh
smolvm machine exec --name example-machine -- as-user sh -c 'DISPLAY=:1 xdotool mousemove 640 400 click 1'
```

To leave a program running after the command returns, start it with `systemd-run --user`:

```sh
smolvm machine exec --name example-machine -- as-user systemd-run --user --collect chromium --no-first-run https://example.com/
```

To change the size, add a [drop-in](https://www.freedesktop.org/software/systemd/man/latest/systemd.unit.html) for `desktop-display.service` that sets `Environment=DESKTOP_SIZE=1920x1080`, then restart the three services. Keep the width and height even for the recording.

## What an agent needs

This page gives a display. Driving it is the agent's part, and no real agent was tried here.

- **A turn Looptender starts sees the display.** In the test, a stand-in for the `claude` command, started by Looptender's service in the machine, had `DISPLAY=:1` and moved the pointer with `xdotool`. `doctor`, run through `as-user`, starts the agent's command without the display, which is harmless.
- **The providers' own computer use is not for this.** As documented on December 30, 2026, Codex computer use is in the desktop app on macOS and Windows, and Claude Code's is on macOS in an interactive session. Neither lists Linux or a session started without a terminal, which is how Looptender starts a headless agent. [Which agents offer it](whole-computer.md#which-agents-offer-it) was checked again on January 1, 2027.
- **What is left is tools the agent calls:** shell commands such as `xdotool` with screenshots, or a browser-automation or desktop-control tool server you install. The agent's own sandbox and permission settings decide whether it may run them and reach the display. Looptender does not change those settings, and this example does not either.

## What the view exposes

- **Who can watch.** The view listens on the machine's own network address, because a published port does not reach a program that listens only inside the machine. With `-p 127.0.0.1:5901:5901` it is reachable from your computer only, by any program there that has the password. A machine that shares a smolvm network with other machines is reachable by them on that port too.
- **The password** is eight characters, which is all this kind of view supports. It keeps other programs on your computer from watching casually. It is not a strong secret, and the view is not encrypted. Do not publish the port on an address other computers can reach.
- **What is on screen is in the recording and the view.** Anything the agent opens there, including a page showing a key or private data, can be seen and recorded.
- **The agent can reach all of it.** The agent runs as the same user, so it can read the password, stop the services and see the display, as with [Looptender's own files](smolvm-inside.md#what-the-agent-can-reach). The view being read-only limits the watcher, not the agent.

## Stop, start and pause

The desktop is three services of the machine's user, so it stops with the machine and comes back with it. In the test it answered 2 seconds after `machine start`, and the view answered from the Mac again. Windows that were open are gone after a stop: nothing starts them again. A pause was not tried.

## What was tested

One run on December 30, 2026: one Mac with Apple silicon, smolvm 1.46.4, one machine created for it (`debian:12`, 4 CPUs, 4096 MB, the two Debian hosts allowed, port 5901 published on `127.0.0.1`), prepared with `prepare.sh` and a build of `main` from after v0.6.0 (`1bbbc535113b`).

| Tried | Result |
| --- | --- |
| `prepare-desktop.sh` on the new machine | Ready in 3 minutes 51 seconds; the three services active; a service of the user had `DISPLAY=:1` |
| `prepare-desktop.sh` again | 9 seconds; services active; the password kept |
| `demo.sh` while `record.sh` recorded 16 seconds | An MP4 file, H.264, 1280 by 800, 16 seconds: the pointer moving, a terminal printing the machine's kernel, a browser showing the local page |
| The published port from the Mac | Answered as a VNC server; with the view listening only inside the machine it did not answer |
| Chromium as the user | Started with its sandbox on, with no extra option; drawing is done in software, with no graphics card |
| `machine stop` and `start` | Desktop and view back by themselves 2 seconds after the start |
| A loop with a stand-in for `claude` that moves the pointer, started by Looptender's service | The turn had `DISPLAY=:1`; the recording shows the pointer moving along its path; `doctor`'s two commands ran without the display |

The scripts also have tests with a stand-in for smolvm, which run with the project's other tests.

### Not tested

- A real agent driving the desktop, any provider's computer use, a tool server, and an agent's sandbox reaching the display.
- Opening the view in Screen Sharing or another viewer: only the server's first answer was read from the Mac.
- A pause, a long recording, sound, a display size other than 1280 by 800, and a page from the network.
- An Ubuntu image, a user other than `looptender`, an Intel computer, and Linux and Windows computers as the host.
- Machines sharing a smolvm network, and the view reached from another computer.
