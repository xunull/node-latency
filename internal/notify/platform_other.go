// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0

//go:build !darwin && !linux && !windows

package notify

import "errors"

func platformDispatch(title, body string) error {
	return errors.New("desktop notification not supported on this platform")
}
