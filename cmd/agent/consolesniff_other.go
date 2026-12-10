//go:build !linux

package main

// openLinkCapture exists only on Linux, where the agent runs on the speaker.
func openLinkCapture(string) (packetSource, error) { return nil, errCaptureUnsupported }
