/*
Copyright 2025 Veloxpack.io

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package rclone

import (
	"context"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/rclone/rclone/cmd/mountlib"
)

// TestCollectVFSMetricsDoesNotHoldMountLock is a regression test for a deadlock of the
// node plugin: collectVFSMetrics held ns.mu.RLock for the whole collection, the mount
// health check took the same RLock again, and a NodePublishVolume finishing meanwhile
// (setMountContext, Lock) left both waiting forever. While the collector is in the
// middle of a collection (blocked sending a metric), the mount table must stay writable.
func TestCollectVFSMetricsDoesNotHoldMountLock(t *testing.T) {
	ns := &NodeServer{mountContext: map[string]*mountContext{}}
	for i := 0; i < 2; i++ {
		ns.mountContext[t.TempDir()] = &mountContext{remoteName: "test-remote", mountPoint: &mountlib.MountPoint{}}
	}
	c := newMetricsCollector(context.Background(), "test-node", "rclone.csi.veloxpack.io", "unix:///csi/csi.sock", ns)

	ch := make(chan prometheus.Metric) // unbuffered: the collector blocks on every send
	done := make(chan struct{})
	go func() {
		c.collectVFSMetrics(ch)
		close(done)
	}()
	// Drain the rest so the collector can finish. If the bug is back the collector is
	// deadlocked and never finishes: give up after a while, leaving it behind.
	defer func() {
		timeout := time.After(5 * time.Second)
		for {
			select {
			case <-ch:
			case <-done:
				return
			case <-timeout:
				return
			}
		}
	}()

	// One health metric received: the collector is inside the health loop and now
	// blocks sending the second one.
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("no metric from collectVFSMetrics")
	}

	written := make(chan struct{})
	go func() {
		ns.setMountContext("/var/lib/kubelet/pods/p/volumes/kubernetes.io~csi/v/mount", &mountContext{})
		close(written)
	}()
	select {
	case <-written:
	case <-time.After(2 * time.Second):
		t.Fatal("setMountContext blocked while metrics were being collected: the collector holds ns.mu")
	}
}

func TestSnapshotMountContexts(t *testing.T) {
	ns := &NodeServer{mountContext: map[string]*mountContext{"/a": {remoteName: "a"}}}
	snap := ns.snapshotMountContexts()
	ns.setMountContext("/b", &mountContext{remoteName: "b"})
	if len(snap) != 1 || snap["/a"] == nil {
		t.Fatalf("snapshot = %v, want only /a", snap)
	}
}
