//go:build !windows

// Copyright 2027 Han Li and contributors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//   http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package process

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"
)

func platformChild(mode string, args []string, check func(error)) {
	switch mode {
	case "kill-self":
		check(syscall.Kill(os.Getpid(), syscall.SIGTERM))
		time.Sleep(time.Minute)
	case "own-group":
		fmt.Print(syscall.Getpgrp() == os.Getpid())
	case "daemon": // leaves the group and keeps stdout open
		daemon := exec.Command(os.Args[0], "beacon", args[0])
		daemon.Stdout = os.Stdout
		daemon.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		check(daemon.Start())
		fmt.Print("started")
		time.Sleep(time.Minute)
	default:
		check(errors.New("unknown mode"))
	}
}

func TestRunReportsASignal(t *testing.T) {
	t.Parallel()
	L := newState(t, Options{})
	must(t, L.DoString(`
		local r = child({"kill-self"})
		assert(r.ok == false and r.code == nil and r.signal == "SIGTERM" and r.timed_out == false)`))
}

// A group of its own takes the terminal away from the program, so it gets one
// only when a timeout needs it.
func TestRunMakesAGroupOnlyForATimeout(t *testing.T) {
	t.Parallel()
	L := newState(t, Options{})
	must(t, L.DoString(`
		assert(child({"own-group"}).stdout == "false")
		assert(child({"own-group"}, {timeout = 30}).stdout == "true")`))
}

func TestRunReturnsAtTheTimeoutWhenADaemonHoldsThePipe(t *testing.T) {
	t.Parallel()
	b := newBeacon(t)
	L := newState(t, Options{})
	start := time.Now()
	must(t, L.DoString(`
		local r = child({"daemon", "`+b.address()+`"}, {timeout = 3})
		assert(r.timed_out and r.signal == "SIGKILL" and r.stdout == "started", r.stdout)`))
	if elapsed := time.Since(start); elapsed > 3*time.Second+2*killGrace {
		t.Errorf("run returned after %s", elapsed)
	}
	b.wait(t)
	if !b.alive(t, 200*time.Millisecond) {
		t.Error("the daemon does not run, so it did not hold the pipe")
	}
}

// Ctrl+C reaches only the group of vfox, and vfox still has to end by the signal.
func TestSignalToVfoxEndsTheGroup(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			t.Parallel()
			b := newBeacon(t)
			vfox := startVfox(t, spawnScript(t, b, ", timeout = 60"))
			b.wait(t)
			must(t, vfox.Process.Signal(sig))
			_ = vfox.Wait()
			if status := vfox.ProcessState.Sys().(syscall.WaitStatus); !status.Signaled() || status.Signal() != sig {
				t.Errorf("vfox ended with %v, want %v", vfox.ProcessState, sig)
			}
			if b.alive(t, 10*time.Second) {
				t.Error("the program outlived vfox")
			}
		})
	}
}

// nohup starts vfox with SIGHUP ignored, which must stay so.
func TestIgnoredSignalStaysIgnored(t *testing.T) {
	t.Parallel()
	sh, err := exec.LookPath("sh")
	must(t, err)
	exe, err := os.Executable()
	must(t, err)
	b := newBeacon(t)
	vfox := exec.Command(sh, "-c", `trap "" HUP; exec "$0" "$@"`, exe, "lua", spawnScript(t, b, ", timeout = 60"))
	vfox.Env = append(os.Environ(), childMode+"=1")
	must(t, vfox.Start())
	defer func() {
		must(t, vfox.Process.Signal(syscall.SIGTERM))
		_ = vfox.Wait()
	}()
	b.wait(t)
	must(t, vfox.Process.Signal(syscall.SIGHUP))
	if !b.alive(t, 500*time.Millisecond) {
		t.Error("an ignored SIGHUP ended the program")
	}
}

func TestRunSetsPWD(t *testing.T) {
	dir := t.TempDir()
	L := newState(t, Options{})
	L.SetGlobal("dir", lua.LString(dir))
	must(t, L.DoString(`
		assert(child({"env", "PWD"}, {cwd = dir}).stdout == "PWD=" .. dir .. ",true\n")
		assert(child({"env", "PWD"}, {cwd = dir, env = {PWD = "/x"}}).stdout == "PWD=/x,true\n")`))
}

// A file that cannot be executed does not hide the program behind it (#1018).
func TestLookupSkipsAFileThatCannotBeExecuted(t *testing.T) {
	first := t.TempDir()
	must(t, os.WriteFile(filepath.Join(first, "alphatool"), nil, 0644))
	second, path := installTool(t, "alphatool")
	t.Setenv("PATH", first+":"+second)
	L := newState(t, Options{})
	L.SetGlobal("path", lua.LString(path))
	L.SetGlobal("first", lua.LString(first))
	must(t, L.DoString(`
		assert(process.which("alphatool") == path)
		assert(child({"exit", "0"}, {program = "alphatool"}).ok)
		local r, err = child({}, {program = "alphatool", env = {PATH = first}})
		assert(r == nil and err:find("permission denied"), err)`))
}
