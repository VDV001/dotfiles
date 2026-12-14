//go:build !darwin

package main

import (
	"os"
	"time"
)

func started(info os.FileInfo) time.Time { return info.ModTime() }
