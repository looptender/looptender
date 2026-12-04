package main

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/registry"
)

func TestDockSkipsDeliveryReaderPreservesStatusAndProjection(t *testing.T) {
	d, _ := dockFixtureReader(t)
	all, err := registry.Load(d.directory)
	if err != nil {
		t.Fatal(err)
	}
	cfgs := map[string]*config.Config{}
	for _, entry := range all.Entries {
		cfg, err := config.Load(entry.ConfigPath)
		if err != nil {
			t.Fatal(err)
		}
		cfgs[entry.ID] = cfg
	}
	calls := 0
	reader := func(cfg *config.Config, now time.Time) *deliveryView {
		calls++
		return readDeliveryStatus(cfg, now)
	}
	d.deliveryReader = reader
	for _, entry := range all.Entries {
		before := calls
		in := d.readLoop(context.Background(), d.directory, entry, all.Entries, cfgs, dockNow)
		if calls != before {
			t.Fatal("dock invoked delivery reader")
		}
		if in.Status == nil {
			t.Fatal("fixture must exercise status path")
		}
		if in.Status.Delivery != nil {
			t.Fatal("dock retained delivery")
		}
		query := func(context.Context, string, string, bool) daemonStatus { return in.Daemon }
		cli, err := readStatus(context.Background(), cfgs[entry.ID], dockNow, d.staleAfter, query)
		if err != nil {
			t.Fatal(err)
		}
		observed, err := readStatusWithOptions(context.Background(), cfgs[entry.ID], dockNow, d.staleAfter, query, statusReadOptions{deliveryReader: reader})
		if err != nil || calls != before+1 {
			t.Fatalf("default reader not invoked once: calls=%d err=%v", calls-before, err)
		}
		// Disk measurement timestamps use the real clock, independently of now.
		// Check their presence/order, then normalize only that live timestamp.
		if in.Status.DiskSpace.MeasuredAt == nil || cli.DiskSpace.MeasuredAt == nil || observed.DiskSpace.MeasuredAt == nil || cli.DiskSpace.MeasuredAt.Before(*in.Status.DiskSpace.MeasuredAt) || observed.DiskSpace.MeasuredAt.Before(*cli.DiskSpace.MeasuredAt) {
			t.Fatal("missing or reversed disk measurement")
		}
		cli.DiskSpace.MeasuredAt = in.Status.DiskSpace.MeasuredAt
		observed.DiskSpace.MeasuredAt = in.Status.DiskSpace.MeasuredAt
		if !reflect.DeepEqual(cli, observed) {
			t.Fatal("default status differs from instrumented real reader")
		}

		// Every field (including private fields), not just the browser JSON, must
		// remain identical after excluding this one optional diagnostic.
		cli.Delivery = nil
		if !reflect.DeepEqual(cli, *in.Status) {
			t.Fatalf("unrelated status changed for %s", entry.ID)
		}
		for _, identifiers := range []bool{false, true} {
			a, an := projectDockLoop(in, dockNow, d.staleAfter, identifiers)
			withDelivery := in
			withDelivery.Status = &observed
			b, bn := projectDockLoop(withDelivery, dockNow, d.staleAfter, identifiers)
			if !reflect.DeepEqual(a, b) || !reflect.DeepEqual(an, bn) {
				t.Fatal("dock projection changed")
			}
		}
	}
}
