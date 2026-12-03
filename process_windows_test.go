package main

import (
	"context"
	"strconv"
	"strings"
	"testing"
)

func TestPowerShellInheritsElevation(t *testing.T) {
	out, err := testShell(t).execute(context.Background(), commandInput{Script: `
$identity = [Security.Principal.WindowsIdentity]::GetCurrent()
$principal = [Security.Principal.WindowsPrincipal]::new($identity)
$principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
`})
	if err != nil || out.ExitCode != 0 {
		t.Fatalf("check PowerShell administrative privileges: %+v, %v", out, err)
	}
	elevated, err := strconv.ParseBool(strings.TrimSpace(out.Stdout))
	if err != nil {
		t.Fatal(err)
	}
	if want := processIsElevated(); elevated != want {
		t.Fatalf("PowerShell administrator privileges = %t, host elevated = %t", elevated, want)
	}
}
