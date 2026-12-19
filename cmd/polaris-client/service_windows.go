//go:build windows

package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"github.com/cuijianzhuang/polaris-client/internal/store"
)

// Windows service support: the daemon runs as the auto-start
// PolarisClient service (LocalSystem) so an app-only install is
// fully functional — the desktop app itself runs no data plane.
// The installer registers the service via `service install`; the
// same subcommands serve manual administration.

const daemonSvcName = "PolarisClient"

// runAsServiceIfNeeded reports whether the process was started by
// the Service Control Manager; if so it serves the SCM protocol
// until stopped and returns handled=true.
func runAsServiceIfNeeded(dirOverride string) (bool, error) {
	isSvc, err := svc.IsWindowsService()
	if err != nil || !isSvc {
		return false, err
	}
	return true, svc.Run(daemonSvcName, &daemonSvc{dirOverride: dirOverride})
}

type daemonSvc struct{ dirOverride string }

func (s *daemonSvc) Execute(_ []string, r <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	const accepted = svc.AcceptStop | svc.AcceptShutdown
	changes <- svc.Status{State: svc.StartPending}
	// A service has no console: log to <state dir>/daemon.log.
	if dir, err := store.DefaultDir(s.dirOverride); err == nil {
		_ = os.MkdirAll(dir, 0o755)
		if f, ferr := os.OpenFile(filepath.Join(dir, "daemon.log"),
			os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); ferr == nil {
			log.SetOutput(f)
			defer f.Close()
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		runDaemonCore(ctx, s.dirOverride)
	}()
	changes <- svc.Status{State: svc.Running, Accepts: accepted}
	for {
		select {
		case c := <-r:
			switch c.Cmd {
			case svc.Stop, svc.Shutdown:
				changes <- svc.Status{State: svc.StopPending}
				cancel()
				<-done
				changes <- svc.Status{State: svc.Stopped}
				return false, 0
			case svc.Interrogate:
				changes <- c.CurrentStatus
			}
		case <-done:
			changes <- svc.Status{State: svc.Stopped}
			return false, 0
		}
	}
}

func cmdService(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: polaris-client service install|uninstall|start|stop|status")
	}
	switch args[0] {
	case "install":
		return svcInstall()
	case "uninstall":
		return svcUninstall()
	case "start":
		return svcControl(svc.Running)
	case "stop":
		return svcControl(svc.Stopped)
	case "status":
		return svcStatus()
	}
	return fmt.Errorf("unknown service action %q", args[0])
}

func svcInstall() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connect to the service manager (run as administrator): %w", err)
	}
	defer m.Disconnect()
	if s, err := m.OpenService(daemonSvcName); err == nil {
		_ = s.Close()
		fmt.Println("service already installed; starting it")
		return svcStartConnected(m)
	}
	s, err := m.CreateService(daemonSvcName, exe, mgr.Config{
		DisplayName: "Polaris Client",
		Description: "Polaris unified client data-plane daemon: mesh, proxy and remote desktop.",
		StartType:   mgr.StartAutomatic,
	}, "daemon")
	if err != nil {
		return fmt.Errorf("create service: %w", err)
	}
	defer s.Close()
	// Restart on failure so a crashed daemon self-heals.
	_ = s.SetRecoveryActions([]mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: 5 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 15 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 60 * time.Second},
	}, 3600)
	if err := s.Start(); err != nil {
		return fmt.Errorf("start service: %w", err)
	}
	fmt.Println("service installed and started")
	return nil
}

func svcStartConnected(m *mgr.Mgr) error {
	s, err := m.OpenService(daemonSvcName)
	if err != nil {
		return err
	}
	defer s.Close()
	st, err := s.Query()
	if err == nil && st.State == svc.Running {
		fmt.Println("service is running")
		return nil
	}
	if err := s.Start(); err != nil {
		return fmt.Errorf("start service: %w", err)
	}
	fmt.Println("service started")
	return nil
}

func svcUninstall() error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connect to the service manager (run as administrator): %w", err)
	}
	defer m.Disconnect()
	s, err := m.OpenService(daemonSvcName)
	if err != nil {
		fmt.Println("service is not installed")
		return nil
	}
	defer s.Close()
	_, _ = s.Control(svc.Stop)
	// Give the daemon a moment to exit before deleting the service.
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		st, err := s.Query()
		if err != nil || st.State == svc.Stopped {
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	if err := s.Delete(); err != nil {
		return fmt.Errorf("delete service: %w", err)
	}
	fmt.Println("service removed")
	return nil
}

func svcControl(want svc.State) error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connect to the service manager (run as administrator): %w", err)
	}
	defer m.Disconnect()
	if want == svc.Running {
		return svcStartConnected(m)
	}
	s, err := m.OpenService(daemonSvcName)
	if err != nil {
		return fmt.Errorf("service is not installed")
	}
	defer s.Close()
	if _, err := s.Control(svc.Stop); err != nil {
		return fmt.Errorf("stop service: %w", err)
	}
	fmt.Println("service stop requested")
	return nil
}

func svcStatus() error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(daemonSvcName)
	if err != nil {
		fmt.Println("service is not installed")
		return nil
	}
	defer s.Close()
	st, err := s.Query()
	if err != nil {
		return err
	}
	names := map[svc.State]string{
		svc.Stopped: "stopped", svc.StartPending: "start pending",
		svc.StopPending: "stop pending", svc.Running: "running",
		svc.ContinuePending: "continue pending", svc.PausePending: "pause pending",
		svc.Paused: "paused",
	}
	fmt.Printf("service %s: %s\n", daemonSvcName, names[st.State])
	return nil
}
