// InteractivePointer: a bounded cursor over an index range — the Go
// analogue of .NET's IInteractivePointer / InteractivePointer (the internal
// cursor type behind the stream contexts; exported here directly so protocol
// walkers can reuse the same boundary semantics).
package streamscribe

import "fmt"

// InteractivePointer is a cursor confined to [start, stop]. Moves that would
// leave the range fail with *PointerOverflowError and leave the cursor
// untouched.
type InteractivePointer struct {
	cur   int
	start int
	stop  int
}

// NewInteractivePointer creates a pointer at start within [start, stop].
func NewInteractivePointer(start, stop int) *InteractivePointer {
	return &InteractivePointer{cur: start, start: start, stop: stop}
}

// Current returns the current position.
func (p *InteractivePointer) Current() int { return p.cur }

// Start returns the start (lower) boundary.
func (p *InteractivePointer) Start() int { return p.start }

// Stop returns the stop (upper) boundary.
func (p *InteractivePointer) Stop() int { return p.stop }

// Advance moves the cursor by +1.
func (p *InteractivePointer) Advance() error { return p.projected(1, false) }

// Regress moves the cursor by -1.
func (p *InteractivePointer) Regress() error { return p.projected(-1, false) }

// SetOffset moves the cursor by a signed offset.
func (p *InteractivePointer) SetOffset(offset int) error { return p.projected(offset, false) }

// SetPosition sets the absolute cursor position.
func (p *InteractivePointer) SetPosition(position int) error { return p.projected(position, true) }

// SetBoundaries changes both boundaries; the current position must stay inside.
func (p *InteractivePointer) SetBoundaries(start, stop int) error {
	if err := p.validateBoundaries(start, stop); err != nil {
		return err
	}
	p.start = start
	p.stop = stop
	return nil
}

// SetStartBoundary changes the start boundary; the current position must
// stay >= it.
func (p *InteractivePointer) SetStartBoundary(start int) error {
	if err := p.validateBoundaries(start, p.stop); err != nil {
		return err
	}
	p.start = start
	return nil
}

// SetStopBoundary changes the stop boundary; the current position must stay
// <= it.
func (p *InteractivePointer) SetStopBoundary(stop int) error {
	if err := p.validateBoundaries(p.start, stop); err != nil {
		return err
	}
	p.stop = stop
	return nil
}

func (p *InteractivePointer) projected(value int, absolute bool) error {
	projectedValue := value
	if !absolute {
		projectedValue = p.cur + value
	}
	if projectedValue < p.start || projectedValue > p.stop {
		return &PointerOverflowError{Msg: fmt.Sprintf(
			"Value of %d has to be contained within the range of %d..%d.", p.cur, p.start, p.stop)}
	}
	p.cur = projectedValue
	return nil
}

func (p *InteractivePointer) validateBoundaries(start, stop int) error {
	if p.cur < start || stop < p.cur {
		return &PointerOverflowError{Msg: fmt.Sprintf(
			"Setting boundaries to range of %d..%d will cause the value of %d to overflow.", start, stop, p.cur)}
	}
	return nil
}
