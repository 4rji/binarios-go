//go:build !darwin

package main

func pixelsPerCm() float64 { return fallbackPixelsPerCm }

func canMoveMouse() bool { return true }
