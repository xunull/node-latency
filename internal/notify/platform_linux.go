// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0

//go:build linux

package notify

import (
	"fmt"
	"os"
	"os/exec"
)

func platformDispatch(title, body string) error {
	if _, err := exec.LookPath("notify-send"); err != nil {
		fmt.Fprintf(os.Stderr, "[notify] %s — %s\n", title, body)
		return err
	}
	return exec.Command("notify-send", "-u", "critical", title, body).Run()
}
