//go:build !darwin

package cut

import (
	"errors"
	"time"
)

var errUnsupported = errors.New("the network is cut only inside a macOS virtual machine")

type host struct{}

func Host() System { return host{} }

func (host) Virtual() (bool, error)                        { return false, errUnsupported }
func (host) MachineID() (string, error)                    { return "", errUnsupported }
func (host) Superuser() bool                               { return false }
func (host) RootOwned(string) error                        { return errUnsupported }
func (host) Run(string, ...string) (string, string, error) { return "", "", errUnsupported }
func (host) CopySelf(string) error                         { return errUnsupported }
func (host) Now() time.Time                                { return time.Now() }
func (host) Sleep(d time.Duration)                         { time.Sleep(d) }
