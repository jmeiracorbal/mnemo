package main

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/internal/agentinit"
	"github.com/jmeiracorbal/mnemo/v2/internal/events"
)

const controllerLaunchLabel = "com.jmeiracorbal.mnemo.controller"
const controllerSystemdName = "mnemo-controller.service"
const controllerWindowsTask = "MnemoController"

//go:embed assets/controller-task.xml
var controllerWindowsTaskTemplate string

// installControllerService registers the installation-owned controller with
// the native user-level service manager. It is never called from MCP startup.
// The service is (re)started only when its definition or the mnemo binary
// changed since the last start, or when it is not running, so repeated setup
// runs do not interrupt live agent sessions.
func installControllerService(home, mnemoBin string) (path string, restarted bool, err error) {
	switch runtime.GOOS {
	case "darwin":
		return installLaunchdController(home, mnemoBin)
	case "linux":
		return installSystemdController(home, mnemoBin)
	case "windows":
		return installWindowsController(home, mnemoBin)
	default:
		return "", false, fmt.Errorf("persistent controller service is not supported on %s", runtime.GOOS)
	}
}

func installLaunchdController(home, mnemoBin string) (string, bool, error) {
	path := filepath.Join(home, "Library", "LaunchAgents", controllerLaunchLabel+".plist")
	unit := controllerLaunchAgentPlist(home, mnemoBin)
	domain := "gui/" + strconv.Itoa(os.Getuid())
	running := func() bool {
		out, err := exec.Command("launchctl", "print", domain+"/"+controllerLaunchLabel).CombinedOutput()
		return err == nil && strings.Contains(string(out), "state = running")
	}
	restart := func() error {
		if err := unloadLaunchdController(domain, path); err != nil { return err }
		if out, err := exec.Command("launchctl", "bootstrap", domain, path).CombinedOutput(); err != nil {
			return fmt.Errorf("bootstrap controller service: %w: %s", err, out)
		}
		return nil
	}
	return ensureControllerService(home, mnemoBin, path, unit, running, restart)
}

func installSystemdController(home, mnemoBin string) (string, bool, error) {
	path := filepath.Join(home, ".config", "systemd", "user", controllerSystemdName)
	unit := controllerSystemdUnit(home, mnemoBin)
	running := func() bool {
		return exec.Command("systemctl", "--user", "is-active", "--quiet", controllerSystemdName).Run() == nil
	}
	restart := func() error {
		for _, args := range [][]string{{"--user", "daemon-reload"}, {"--user", "enable", controllerSystemdName}, {"--user", "restart", controllerSystemdName}} {
			if out, err := exec.Command("systemctl", args...).CombinedOutput(); err != nil {
				return fmt.Errorf("systemd controller service: %w: %s", err, out)
			}
		}
		return nil
	}
	return ensureControllerService(home, mnemoBin, path, unit, running, restart)
}

func installWindowsController(home, mnemoBin string) (string, bool, error) {
	path := filepath.Join(home, ".mnemo", "controller-task.xml")
	unit := controllerWindowsTaskXML(mnemoBin)
	running := func() bool {
		out, err := exec.Command("schtasks", "/Query", "/TN", controllerWindowsTask, "/FO", "LIST").CombinedOutput()
		return err == nil && strings.Contains(string(out), "Running")
	}
	restart := func() error {
		out, err := exec.Command("schtasks", "/Query", "/TN", controllerWindowsTask, "/FO", "LIST").CombinedOutput()
		if err != nil && !strings.Contains(strings.ToLower(string(out)), "cannot find") { return fmt.Errorf("inspect controller task: %w: %s", err, out) }
		if err == nil {
			if err := stopWindowsController(home); err != nil { return err }
		}
		if out, err := exec.Command("schtasks", "/Create", "/TN", controllerWindowsTask, "/XML", path, "/F").CombinedOutput(); err != nil {
			return fmt.Errorf("register Windows controller task: %w: %s", err, out)
		}
		if out, err := exec.Command("schtasks", "/Run", "/TN", controllerWindowsTask).CombinedOutput(); err != nil {
			return fmt.Errorf("start Windows controller task: %w: %s", err, out)
		}
		return nil
	}
	return ensureControllerService(home, mnemoBin, path, unit, running, restart)
}

// ensureControllerService writes the service definition when it changed and
// restarts the service when the definition or binary changed since the last
// recorded start, or when the service is not running.
func ensureControllerService(home, mnemoBin, path, unit string, running func() bool, restart func() error) (string, bool, error) {
	if _, err := agentinit.WriteFileIfChanged(path, []byte(unit), 0644); err != nil {
		return "", false, err
	}
	stampPath := filepath.Join(home, ".mnemo", controllerStampName)
	stamp, err := controllerStamp(unit, mnemoBin)
	if err != nil { return "", false, err }
	previous, err := os.ReadFile(stampPath)
	if err != nil && !os.IsNotExist(err) { return "", false, err }
	if string(previous) == stamp && running() {
		return path, false, nil
	}
	if err := restart(); err != nil {
		return "", false, err
	}
	if _, err := agentinit.WriteFileIfChanged(stampPath, []byte(stamp), 0644); err != nil {
		return "", false, err
	}
	return path, true, nil
}

const controllerStampName = "controller.stamp"

// controllerStamp identifies the service definition and binary the controller
// was started with. An unreadable binary prevents service installation.
func controllerStamp(unit, mnemoBin string) (string, error) {
	bin, err := exec.LookPath(mnemoBin)
	if err != nil { return "", err }
	data, err := os.ReadFile(bin)
	if err != nil { return "", err }
	unitSum := sha256.Sum256([]byte(unit))
	binSum := sha256.Sum256(data)
	return fmt.Sprintf("unit %x\nbinary %x\n", unitSum, binSum), nil
}

// uninstallControllerService removes the installation-owned controller. It is
// intentionally coupled to setup uninstall: removing an agent integration must
// not leave a background process owning the user's database.
func uninstallControllerService(home string) (path string, result error) {
	defer func() {
		if result == nil { result = removeIfExists(filepath.Join(home, ".mnemo", events.ControllerStateFilename)) }
	}()
	if err := removeIfExists(filepath.Join(home, ".mnemo", controllerStampName)); err != nil {
		return "", err
	}
	switch runtime.GOOS {
	case "darwin":
		path := filepath.Join(home, "Library", "LaunchAgents", controllerLaunchLabel+".plist")
		domain := "gui/" + strconv.Itoa(os.Getuid())
		if err := unloadLaunchdController(domain, path); err != nil { return "", err }
		if err := removeIfExists(path); err != nil {
			return "", err
		}
		return path, nil
	case "linux":
		path := filepath.Join(home, ".config", "systemd", "user", controllerSystemdName)
		if _, err := os.Stat(path); os.IsNotExist(err) {
			return "", nil
		} else if err != nil {
			return "", err
		}
		if out, err := exec.Command("systemctl", "--user", "disable", "--now", controllerSystemdName).CombinedOutput(); err != nil {
			return "", fmt.Errorf("stop systemd controller service: %w: %s", err, out)
		}
		if err := removeIfExists(path); err != nil {
			return "", err
		}
		if out, err := exec.Command("systemctl", "--user", "daemon-reload").CombinedOutput(); err != nil {
			return "", fmt.Errorf("reload systemd units: %w: %s", err, out)
		}
		return path, nil
	case "windows":
		path := filepath.Join(home, ".mnemo", "controller-task.xml")
		if out, err := exec.Command("schtasks", "/Delete", "/TN", controllerWindowsTask, "/F").CombinedOutput(); err != nil && !strings.Contains(strings.ToLower(string(out)), "cannot find") {
			return "", fmt.Errorf("remove Windows controller task: %w: %s", err, out)
		}
		if err := removeIfExists(path); err != nil {
			return "", err
		}
		return path, nil
	default:
		return "", fmt.Errorf("persistent controller service is not supported on %s", runtime.GOOS)
	}
}

func removeIfExists(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func controllerLaunchAgentPlist(home, mnemoBin string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict><key>Label</key><string>%s</string><key>ProgramArguments</key><array><string>%s</string><string>controller</string><string>serve</string></array><key>EnvironmentVariables</key><dict><key>HOME</key><string>%s</string></dict><key>RunAtLoad</key><true/><key>KeepAlive</key><true/><key>StandardOutPath</key><string>%s</string><key>StandardErrorPath</key><string>%s</string></dict></plist>
`, xmlEscape(controllerLaunchLabel), xmlEscape(mnemoBin), xmlEscape(home), xmlEscape(filepath.Join(home, ".mnemo", "controller.log")), xmlEscape(filepath.Join(home, ".mnemo", "controller.err.log")))
}

func controllerSystemdUnit(home, mnemoBin string) string {
	return fmt.Sprintf("[Unit]\nDescription=mnemo global controller\n[Service]\nExecStart=%s controller serve\nEnvironment=%s\nRestart=on-failure\nRestartSec=1\n[Install]\nWantedBy=default.target\n", strconv.Quote(mnemoBin), strconv.Quote("HOME="+home))
}

func controllerWindowsTaskXML(mnemoBin string) string {
	return strings.ReplaceAll(controllerWindowsTaskTemplate, "{{MNEMO_BIN}}", xmlEscape(mnemoBin))
}

func xmlEscape(value string) string {
	var escaped strings.Builder
	_ = xml.EscapeText(&escaped, []byte(value))
	return escaped.String()
}


// stopControllerService quiesces the installation-owned controller before
// taking a SQLite recovery point. A stopped controller must not be restarted
// until after the recovery point and migration transaction are settled.
func stopControllerService(home string) error {
	switch runtime.GOOS {
	case "darwin":
		path := filepath.Join(home, "Library", "LaunchAgents", controllerLaunchLabel+".plist")
		if _, err := os.Stat(path); err != nil {
			return fmt.Errorf("controller service definition: %w", err)
		}
		domain := "gui/" + strconv.Itoa(os.Getuid())
		return unloadLaunchdController(domain, path)
	case "linux":
		path := filepath.Join(home, ".config", "systemd", "user", controllerSystemdName)
		if _, err := os.Stat(path); err != nil {
			return fmt.Errorf("controller service definition: %w", err)
		}
		if output, err := exec.Command("systemctl", "--user", "stop", controllerSystemdName).CombinedOutput(); err != nil {
			return fmt.Errorf("stop systemd controller: %w: %s", err, output)
		}
		if err := exec.Command("systemctl", "--user", "is-active", "--quiet", controllerSystemdName).Run(); err == nil {
			return fmt.Errorf("systemd controller remains active after stop")
		}
		return nil
	case "windows":
		return stopWindowsController(home)
	default:
		return fmt.Errorf("controller stop is unsupported on %s", runtime.GOOS)
	}
}

// confirmManagedControllerStopped checks the native manager rather than
// equating an unresponsive health probe with a stopped database writer.
func confirmManagedControllerStopped(home string) error {
	switch runtime.GOOS {
	case "darwin":
		path := filepath.Join(home, "Library", "LaunchAgents", controllerLaunchLabel+".plist")
		if _, err := os.Stat(path); os.IsNotExist(err) { return nil } else if err != nil { return err }
		domain := "gui/" + strconv.Itoa(os.Getuid())
		output, err := exec.Command("launchctl", "print", domain+"/"+controllerLaunchLabel).CombinedOutput()
		if err != nil && strings.Contains(strings.ToLower(string(output)), "could not find service") { return nil }
		if err != nil { return fmt.Errorf("cannot verify launchd controller state: %w: %s",err,output) }
		return fmt.Errorf("launchd controller is still registered; database recovery requires it stopped")
	case "linux":
		path := filepath.Join(home,".config","systemd","user",controllerSystemdName)
		if _,err:=os.Stat(path);os.IsNotExist(err){return nil}else if err!=nil{return err}
		output,err:=exec.Command("systemctl","--user","is-active",controllerSystemdName).CombinedOutput()
		state:=strings.TrimSpace(string(output))
		if err!=nil && (state=="inactive" || state=="failed") { return nil }
		if err!=nil {return fmt.Errorf("cannot verify systemd controller state: %w: %s",err,output)}
		return fmt.Errorf("systemd controller is %s; database recovery requires it stopped",state)
	case "windows":
		path:=filepath.Join(home,".mnemo","controller-task.xml")
		if _,err:=os.Stat(path);os.IsNotExist(err){return nil}else if err!=nil{return err}
		output,err:=exec.Command("schtasks","/Query","/TN",controllerWindowsTask,"/FO","LIST").CombinedOutput()
		if err!=nil{return fmt.Errorf("cannot verify Windows controller task: %w: %s",err,output)}
		state:=strings.ToLower(string(output))
		if strings.Contains(state,"running"){return fmt.Errorf("windows controller is running")}
		if strings.Contains(state,"ready") || strings.Contains(state,"disabled"){return nil}
		return fmt.Errorf("windows controller task state is unknown: %s",output)
	default:
		return fmt.Errorf("controller service state verification unsupported on %s", runtime.GOOS)
	}
}


// startControllerService starts the already installed native service; setup
// remains the sole owner of its service definition and binary stamp.
func startControllerService(home string) error {
	var name string
	var args []string
	switch runtime.GOOS {
	case "darwin":
		domain := "gui/" + strconv.Itoa(os.Getuid())
		path := filepath.Join(home, "Library", "LaunchAgents", controllerLaunchLabel+".plist")
		if _, err := os.Stat(path); err != nil { return err }
		name = "launchctl"
		out, err := exec.Command(name, "print", domain+"/"+controllerLaunchLabel).CombinedOutput()
		if err == nil {
			args = []string{"kickstart", domain+"/"+controllerLaunchLabel}
		} else if strings.Contains(strings.ToLower(string(out)), "could not find service") {
			args = []string{"bootstrap", domain, path}
		} else { return fmt.Errorf("inspect launchd controller: %w: %s", err, out) }
	case "linux":
		name = "systemctl"
		args = []string{"--user", "start", controllerSystemdName}
	case "windows":
		name = "schtasks"
		args = []string{"/Run", "/TN", controllerWindowsTask}
	default:
		return fmt.Errorf("controller start is unsupported on %s", runtime.GOOS)
	}
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("start controller service: %w: %s", err, out)
	}
	return nil
}

func stopWindowsController(home string) error {
	if err := confirmManagedControllerStopped(home); err == nil { return nil }
	root := filepath.Join(home, ".mnemo")
	state, err := events.ReadControllerState(root)
	if err != nil { return err }
	ctx, cancel := context.WithTimeout(context.Background(), controllerLifecycleTimeout)
	defer cancel()
	if err := events.RequestLifecycle(ctx, root, state, events.ActionStop); err != nil { return err }
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := confirmManagedControllerStopped(home); err == nil { return nil }
		select {
		case <-ctx.Done(): return fmt.Errorf("controller did not stop on Windows: %w", ctx.Err())
		case <-ticker.C:
		}
	}
}

// unloadLaunchdController uses one native stop path. A job that is already
// absent is a successful stop; other manager errors are never ignored.
func unloadLaunchdController(domain, path string) error {
	target := domain + "/" + controllerLaunchLabel
	out, err := exec.Command("launchctl", "print", target).CombinedOutput()
	if err != nil {
		if strings.Contains(strings.ToLower(string(out)), "could not find service") { return nil }
		return fmt.Errorf("inspect launchd controller: %w: %s", err, out)
	}
	if out, err := exec.Command("launchctl", "bootout", domain, path).CombinedOutput(); err != nil {
		return fmt.Errorf("stop launchd controller: %w: %s", err, out)
	}
	return nil
}
