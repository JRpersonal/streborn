//go:build !linux

package main

import (
	"context"
	"log/slog"
)

// startCarrierWatch exists only on Linux, where the agent runs on the
// speaker; elsewhere the lease recovery measures on its ticks.
func startCarrierWatch(context.Context, *slog.Logger) *carrierLog { return &carrierLog{} }
