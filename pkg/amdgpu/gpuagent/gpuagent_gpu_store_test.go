/**
# Copyright (c) Advanced Micro Devices, Inc. All rights reserved.
#
# Licensed under the Apache License, Version 2.0 (the \"License\");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an \"AS IS\" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.
**/

package gpuagent

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/prometheus/common/expfmt"
	"gotest.tools/assert"

	"github.com/ROCm/device-metrics-exporter/pkg/exporter/gen/exportermetrics"
	"github.com/ROCm/device-metrics-exporter/pkg/exporter/globals"
	"github.com/ROCm/device-metrics-exporter/pkg/exporter/snapshotstore"
)

func gpuClientFrom(t *testing.T, ga *GPUAgentClient) *GPUAgentGPUClient {
	for _, c := range ga.clients {
		if c.GetDeviceType() == globals.GPUDevice {
			return c.(*GPUAgentGPUClient)
		}
	}
	t.Fatal("no GPU client found")
	return nil
}

// TestGPUStoreParity gates the store writer: for the shared GPU mock fixture, the
// store -> StoreCollector exposition must be byte-identical to the existing
// GaugeVec registry exposition. UpdateMetricsStats populates both paths; we then
// diff the StoreCollector against the live registry text.
func TestGPUStoreParity(t *testing.T) {
	teardown := setupTest(t)
	defer teardown(t)

	ga := getNewAgent(t)
	defer ga.Close()
	assert.NilError(t, ga.InitConfigs())
	assert.NilError(t, ga.UpdateMetricsStats(context.Background()))

	gpu := gpuClientFrom(t, ga)

	// Encode the old GaugeVec registry (prefix-wrapped) as the expected text.
	mfs, err := mh.GetRegistry().Gather()
	assert.NilError(t, err)
	assert.Assert(t, len(mfs) > 0, "no populated GPU gauge families; fixture produced nothing to compare")
	var regBuf bytes.Buffer
	enc := expfmt.NewEncoder(&regBuf, expfmt.NewFormat(expfmt.TypeTextPlain))
	for _, mf := range mfs {
		assert.NilError(t, enc.Encode(mf))
	}

	descs, err := gpu.gpuStoreFieldDescs()
	assert.NilError(t, err)

	// The store -> StoreCollector output must reproduce the registry exactly.
	coll := snapshotstore.NewStoreCollector(mh.GetStore(), descs)
	if err := testutil.CollectAndCompare(coll, bytes.NewReader(regBuf.Bytes())); err != nil {
		t.Fatalf("store/gauge parity mismatch:\n%v", err)
	}
}

// TestGPUStoreNodeTotalSeeded asserts gpu_nodes_total is present at value 0 with
// node labels after InitConfigs alone (startup seed): zero GPUs, before any fetch.
func TestGPUStoreNodeTotalSeeded(t *testing.T) {
	teardown := setupTest(t)
	defer teardown(t)

	ga := getNewAgent(t)
	defer ga.Close()
	assert.NilError(t, ga.InitConfigs())
	// Deliberately no UpdateMetricsStats: only the startup seed has run.

	gpu := gpuClientFrom(t, ga)
	snap := mh.GetStore().Snapshot(gpu.nodeStoreKey())
	assert.Assert(t, snap != nil, "node total slot must exist after seed")

	s, ok := snap.Get(gpuNodesTotalField)
	assert.Assert(t, ok, "%s must be seeded", gpuNodesTotalField)
	assert.Equal(t, s.Value, float64(0), "%s must be 0 at seed", gpuNodesTotalField)
	hostLabel := strings.ToLower(exportermetrics.MetricLabel_HOSTNAME.String())
	_, hasHost := s.Labels[hostLabel]
	assert.Assert(t, hasHost, "%s must carry node label %q", gpuNodesTotalField, hostLabel)

	// Descriptor must always include gpu_nodes_total, independent of fetch state.
	descs, err := gpu.gpuStoreFieldDescs()
	assert.NilError(t, err)
	found := false
	for _, d := range descs {
		if d.Field == gpuNodesTotalField {
			found = true
		}
	}
	assert.Assert(t, found, "descriptor for %s must always be present", gpuNodesTotalField)
}

// TestGPUStoreDropsExitedProcessRows: each pull must drop store rows of exited
// processes; only live process_ids stay.
func TestGPUStoreDropsExitedProcessRows(t *testing.T) {
	teardown := setupTest(t)
	defer teardown(t)

	ga := getNewAgent(t)
	defer ga.Close()
	assert.NilError(t, ga.InitConfigs())
	assert.NilError(t, ga.UpdateMetricsStats(context.Background()))

	gpu := gpuClientFrom(t, ga)
	procField := exportermetrics.GPUMetricField_GPU_PROCESS_CU_OCCUPANCY.String()
	gpu.exportFieldMapMu.Lock()
	gpu.exportFieldMap[procField] = true
	gpu.exportFieldMapMu.Unlock()
	resp, _, err := gpu.getGPUs(gpu.gCache.gpuGetFilter, &gpu.gCache.metricsCache)
	assert.NilError(t, err)
	labels := gpu.populateLabelsFromGPU(nil, resp.Response[0], nil)

	store := mh.GetStore()
	pids := func() map[string]bool {
		out := map[string]bool{}
		for _, snap := range store.Snapshots() {
			if s, ok := snap.Get(strings.ToLower(procField)); ok {
				out[s.Labels["process_id"]] = true
			}
		}
		return out
	}
	for i := 1; i <= 50; i++ {
		gpu.metrics.gpuProcessCuOcc.Reset()
		pid := fmt.Sprintf("%d", 1000+i)
		labels["process_id"] = pid
		gpu.metrics.gpuProcessCuOcc.With(labels).Set(10)
		assert.NilError(t, gpu.publishGPUMetricsToStore(store))
		got := pids()
		assert.Assert(t, len(got) == 1 && got[pid], "round %d: want only %s, got %v", i, pid, got)
	}
}

// TestGPUPullResetsGauges: a GaugeVec row from an exited process must not
// survive the next pull, in the gauges or the store.
func TestGPUPullResetsGauges(t *testing.T) {
	teardown := setupTest(t)
	defer teardown(t)

	ga := getNewAgent(t)
	defer ga.Close()
	assert.NilError(t, ga.InitConfigs())
	assert.NilError(t, ga.UpdateMetricsStats(context.Background()))

	gpu := gpuClientFrom(t, ga)
	procField := exportermetrics.GPUMetricField_GPU_PROCESS_CU_OCCUPANCY.String()
	gpu.exportFieldMapMu.Lock()
	gpu.exportFieldMap[procField] = true
	gpu.exportFieldMapMu.Unlock()
	resp, _, err := gpu.getGPUs(gpu.gCache.gpuGetFilter, &gpu.gCache.metricsCache)
	assert.NilError(t, err)
	labels := gpu.populateLabelsFromGPU(nil, resp.Response[0], nil)
	labels["process_id"] = "424242"
	gpu.metrics.gpuProcessCuOcc.With(labels).Set(10)
	assert.NilError(t, gpu.publishGPUMetricsToStore(mh.GetStore()))

	stale := func() (gauge, store int) {
		fams, err := gpu.gatherGPUFamilies()
		assert.NilError(t, err)
		for _, mf := range fams {
			for _, m := range mf.GetMetric() {
				for _, lp := range m.GetLabel() {
					if lp.GetName() == "process_id" && lp.GetValue() == "424242" {
						gauge++
					}
				}
			}
		}
		for _, snap := range mh.GetStore().Snapshots() {
			if s, ok := snap.Get(strings.ToLower(procField)); ok && s.Labels["process_id"] == "424242" {
				store++
			}
		}
		return
	}
	g, s := stale()
	assert.Assert(t, g == 1 && s == 1, "precondition (gauge=%d store=%d)", g, s)
	assert.NilError(t, ga.UpdateMetricsStats(context.Background()))
	g, s = stale()
	assert.Equal(t, g, 0, "stale gauge row must be reset")
	assert.Equal(t, s, 0, "stale store row must be dropped")
}

// TestGPUFailedFetchDropsTelemetry: a fetch that fails after GPUGet must still
// let dropStaleGPUTelemetry clear the served telemetry (gauges not yet reset).
func TestGPUFailedFetchDropsTelemetry(t *testing.T) {
	teardown := setupTest(t)
	defer teardown(t)

	ga := getNewAgent(t)
	defer ga.Close()
	assert.NilError(t, ga.InitConfigs())
	assert.NilError(t, ga.UpdateMetricsStats(context.Background()))
	gpu := gpuClientFrom(t, ga)
	store := mh.GetStore()
	telemetry := func() int {
		n := 0
		for _, snap := range store.Snapshots() {
			snap.Range(func(field string, _ snapshotstore.Sample) bool {
				if field != gpuHealthField && field != gpuNodesTotalField {
					n++
				}
				return true
			})
		}
		return n
	}
	assert.Assert(t, telemetry() > 0, "precondition: telemetry published")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	assert.Assert(t, gpu.fetchMetricsOnce(ctx) != nil, "cancelled fetch must fail")
	assert.Equal(t, telemetry(), 0, "stale GPU telemetry must not be served after a failed fetch")
}
