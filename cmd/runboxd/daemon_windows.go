//go:build windows

package main

import (
	"context"

	"golang.org/x/sys/windows/svc"
)

type runboxWindowsService struct {
	runFn func(context.Context) error
	err   error
}

func (s *runboxWindowsService) Execute(_ []string, r <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	const cmdsAccepted = svc.AcceptStop | svc.AcceptShutdown
	changes <- svc.Status{State: svc.StartPending}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- s.runFn(ctx)
	}()

	changes <- svc.Status{State: svc.Running, Accepts: cmdsAccepted}

	for {
		select {
		case err := <-done:
			s.err = err
			changes <- svc.Status{State: svc.Stopped}
			if err != nil {
				return false, 1
			}
			return false, 0
		case c := <-r:
			switch c.Cmd {
			case svc.Interrogate:
				changes <- c.CurrentStatus
			case svc.Stop, svc.Shutdown:
				changes <- svc.Status{State: svc.StopPending}
				cancel()
				s.err = <-done
				changes <- svc.Status{State: svc.Stopped}
				return false, 0
			}
		}
	}
}

func maybeRunAsPlatformService(runFn func(context.Context) error) (bool, error) {
	isSvc, err := svc.IsWindowsService()
	if err != nil || !isSvc {
		return false, nil
	}
	handler := &runboxWindowsService{runFn: runFn}
	if runErr := svc.Run("RunboxDaemon", handler); runErr != nil {
		return true, runErr
	}
	return true, handler.err
}
