//go:build !unix

package main

func panelRestrictUmask() func() { return func() {} }

func panelCloseInheritedOnExec() {}
