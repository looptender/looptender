//go:build !unix

package main

import "context"

func routerLiveFromChannel(context.Context) routerLive { return routerLive{} }
