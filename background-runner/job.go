package backgroundrunner

import "context"

type Job interface {
	Run(ctx context.Context) error
	Stop()
}

type JobFunc func(ctx context.Context) error

func (f JobFunc) Run(ctx context.Context) error {
	if f == nil {
		return ErrNilJob
	}
	return f(ctx)
}

func (JobFunc) Stop() {}
