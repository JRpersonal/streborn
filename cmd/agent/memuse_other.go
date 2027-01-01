//go:build !linux

package main

func tmpfsUse([]string) []sizedName { return nil }

func tmpfsFiles([]sizedName) []sizedName { return nil }
