//go:build !darwin && !linux

package main

import "os"

func lockHeld(*os.File) bool { return false }
