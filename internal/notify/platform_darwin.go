// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0

//go:build darwin

package notify

import (
	"fmt"
	"os/exec"
)

func platformDispatch(title, body string) error {
	return exec.Command("osascript", "-e",
		fmt.Sprintf(`display notification %q with title %q`, body, title)).Run()
}
