package adaptivecache

import (
	"time"

	"github.com/zhunkoff/go-ext/ringbuffer"
)

// frequencyTracker retains the most recent call timestamps. The caller must
// synchronize access and supply times from a monotonic clock in registration
// order. Its zero value represents unconditional activation without frequency
// deactivation.
type frequencyTracker struct {
	history      *ringbuffer.Buffer[time.Time]
	window       time.Duration
	disableBelow int
}

// newFrequencyTracker assumes opts has been validated.
func newFrequencyTracker(opts Options) frequencyTracker {
	enableAt := opts.effectiveEnableAt()
	if enableAt == 1 && opts.DisableBelow == 0 {
		return frequencyTracker{}
	}
	return frequencyTracker{
		history:      ringbuffer.New[time.Time](enableAt),
		window:       opts.Window,
		disableBelow: opts.DisableBelow,
	}
}

func (f *frequencyTracker) record(now time.Time) {
	if f.history != nil {
		f.history.Push(now)
	}
}

// canActivate reports whether the activation threshold is met after the
// current call has been recorded.
func (f *frequencyTracker) canActivate(now time.Time) bool {
	if f.history == nil {
		return true
	}
	if !f.history.IsFull() {
		return false
	}
	oldest, _ := f.history.Peek()
	return now.Sub(oldest) < f.window
}

// shouldDeactivate reports whether the current frequency is below a positive
// deactivation threshold. The caller checks this before recording a new call.
func (f *frequencyTracker) shouldDeactivate(now time.Time) bool {
	if f.disableBelow == 0 {
		return false
	}
	_, ok := f.deactivationRegistration(now)
	return !ok
}

// deactivationDeadline returns the time when the frequency will drop below
// the deactivation threshold without further calls. It reports false when
// deactivation is disabled or the frequency is already below the threshold.
func (f *frequencyTracker) deactivationDeadline(now time.Time) (time.Time, bool) {
	if f.disableBelow == 0 {
		return time.Time{}, false
	}
	registration, ok := f.deactivationRegistration(now)
	if !ok {
		return time.Time{}, false
	}
	return registration.Add(f.window), true
}

// deactivationRegistration returns the DisableBelow-th most recent call if it
// is still in the window. The caller must ensure DisableBelow is positive.
func (f *frequencyTracker) deactivationRegistration(now time.Time) (time.Time, bool) {
	registration, ok := f.history.At(f.history.Len() - f.disableBelow)
	if !ok || now.Sub(registration) >= f.window {
		return time.Time{}, false
	}
	return registration, true
}
