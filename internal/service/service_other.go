//go:build !windows

package service

import "context"

// Run always returns false, because other systems start programs in the background like any other
// program.
func Run(func(context.Context) error) bool { return false }
