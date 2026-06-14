// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0

//go:build windows

package notify

import "os/exec"

func platformDispatch(title, body string) error {
	return exec.Command("msg", "*", title+"\n\n"+body).Run()
}
