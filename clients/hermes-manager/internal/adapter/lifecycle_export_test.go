package adapter

import "context"

// LifecycleProcess is a test-only process boundary. The external lifecycle suite
// uses the production Base and Manager together without registering an OS service.
type LifecycleProcess struct {
	Start   func(context.Context) error
	Stop    func(context.Context) error
	Running func(context.Context) (bool, error)
}

func (p LifecycleProcess) start(ctx context.Context) error           { return p.Start(ctx) }
func (p LifecycleProcess) stop(ctx context.Context) error            { return p.Stop(ctx) }
func (p LifecycleProcess) running(ctx context.Context) (bool, error) { return p.Running(ctx) }

func NewLifecycleTestAdapter(options Options, process LifecycleProcess) (*Base, error) {
	return newBase(options, process)
}
