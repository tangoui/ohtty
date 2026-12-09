package update

import (
	"context"
	"errors"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"time"
)

func replaceAndStart(ctx context.Context, exchange func() error, start func(context.Context) error, stop func(), confirm func() error) error {
	restart := func() error {
		recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), startupTimeout)
		defer cancel()
		return start(recovery)
	}
	if err := exchange(); err != nil {
		return errors.Join(err, restart())
	}
	err := start(ctx)
	if err == nil {
		err = confirm()
	}
	if err == nil {
		return nil
	}
	stop()
	if rollbackErr := exchange(); rollbackErr != nil {
		return errors.Join(err, i18n.WrapError(rollbackErr, "updateErrors.rollbackFailed", "error", rollbackErr))
	}
	return errors.Join(err, restart())
}

const startupTimeout = 45 * time.Second
