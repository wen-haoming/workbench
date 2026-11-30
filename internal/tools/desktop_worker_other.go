//go:build !darwin

package tools

import (
	"context"
	"errors"

	"tether/internal/config"
)

func RunDesktopWorker(_ context.Context, _ *config.AppConfig) error {
	return errors.New("Workbench Desktop 仅支持 macOS")
}
