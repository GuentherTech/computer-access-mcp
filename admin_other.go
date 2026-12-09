//go:build !windows

package main

import "errors"

const adminWorkerSupported = false

func launchAdminWorker(string, string, bool) error {
	return errors.New("administrator mode requires Windows")
}

func runAdminWorker([]string) error {
	return errors.New("administrator mode requires Windows")
}
