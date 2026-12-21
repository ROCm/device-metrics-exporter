/*
*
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
*
*/
package gpuagent

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ROCm/device-metrics-exporter/pkg/amdgpu/fsysdevice"
	"github.com/ROCm/device-metrics-exporter/pkg/amdgpu/gen/amdgpu"
	"github.com/ROCm/device-metrics-exporter/pkg/amdgpu/rocprofiler"
	"github.com/ROCm/device-metrics-exporter/pkg/events"
	"github.com/ROCm/device-metrics-exporter/pkg/exporter/gen/exportermetrics"
	"github.com/ROCm/device-metrics-exporter/pkg/exporter/gen/metricssvc"
	"github.com/ROCm/device-metrics-exporter/pkg/exporter/globals"
	"github.com/ROCm/device-metrics-exporter/pkg/exporter/logger"
	"github.com/ROCm/device-metrics-exporter/pkg/exporter/scheduler"
	"github.com/ROCm/device-metrics-exporter/pkg/exporter/utils"
	"github.com/ROCm/device-metrics-exporter/pkg/types"
	"github.com/gofrs/uuid"
	"github.com/prometheus/client_golang/prometheus"
)

const (
	// cachgpuid are updated after this many pull request
	refreshInterval = 30 * time.Second
	queryTimeout    = 15 * time.Second
	cacheTimer      = 15 * time.Second

	cperQueryTimeout    = 60 * time.Second // higher than queryTimeout to handle 128-entry payloads
	cperTimestampLayout = "2006-01-02 15:04:05"
)

// gpuGetFilterGroups maps each skippable attribute group to the fields sourced
// from it; a group is safe to skip only when none of its fields are enabled.
// ECC, PCIeStatus and UALinkStatus are absent because they are never skipped
// (health validation consumes the first two). Fields from ungated collectors
// (temperature, power, GPU_TOTAL_VRAM, etc.) are always fetched and not listed.
var gpuGetFilterGroups = map[string][]exportermetrics.GPUMetricField{
	"clock": {
		exportermetrics.GPUMetricField_GPU_CLOCK,
		exportermetrics.GPUMetricField_GPU_MIN_CLOCK,
		exportermetrics.GPUMetricField_GPU_MAX_CLOCK,
		// amdsmi backend fills VRAMStatus.MaxBandwidth inside clock status (not GIM)
		exportermetrics.GPUMetricField_GPU_VRAM_MAX_BANDWIDTH,
	},
	"pcieStats": {
		exportermetrics.GPUMetricField_PCIE_REPLAY_COUNT,
		exportermetrics.GPUMetricField_PCIE_RECOVERY_COUNT,
		exportermetrics.GPUMetricField_PCIE_REPLAY_ROLLOVER_COUNT,
		exportermetrics.GPUMetricField_PCIE_NACK_SENT_COUNT,
		exportermetrics.GPUMetricField_PCIE_NACK_RECEIVED_COUNT,
		exportermetrics.GPUMetricField_PCIE_RX,
		exportermetrics.GPUMetricField_PCIE_TX,
		exportermetrics.GPUMetricField_PCIE_BIDIRECTIONAL_BANDWIDTH,
	},
	"vramUsage": {
		exportermetrics.GPUMetricField_GPU_TOTAL_VISIBLE_VRAM,
		exportermetrics.GPUMetricField_GPU_USED_VISIBLE_VRAM,
		exportermetrics.GPUMetricField_GPU_FREE_VISIBLE_VRAM,
		exportermetrics.GPUMetricField_GPU_TOTAL_GTT,
		exportermetrics.GPUMetricField_GPU_USED_GTT,
		exportermetrics.GPUMetricField_GPU_FREE_GTT,
		exportermetrics.GPUMetricField_GPU_USED_VRAM,
		exportermetrics.GPUMetricField_GPU_FREE_VRAM,
	},
	"activity": {
		exportermetrics.GPUMetricField_GPU_GFX_ACTIVITY,
		exportermetrics.GPUMetricField_GPU_UMC_ACTIVITY,
		exportermetrics.GPUMetricField_GPU_MMA_ACTIVITY,
		exportermetrics.GPUMetricField_GPU_VCN_ACTIVITY,
		exportermetrics.GPUMetricField_GPU_JPEG_ACTIVITY,
		exportermetrics.GPUMetricField_GPU_GFX_BUSY_INSTANTANEOUS,
		exportermetrics.GPUMetricField_GPU_VCN_BUSY_INSTANTANEOUS,
		exportermetrics.GPUMetricField_GPU_JPEG_BUSY_INSTANTANEOUS,
	},
}

// gpuGetFilterGroupPrefixes maps groups whose fields share a name prefix. GPU_XGMI_*
// covers both the XGMI error status and the XGMI link counters.
var gpuGetFilterGroupPrefixes = map[string][]string{
	"violation": {"GPU_VIOLATION_"},
	"xgmi":      {"GPU_XGMI_"},
}

// cperRefreshInterval is 2s in sim mode, 30s in production.
var cperRefreshInterval = func() time.Duration {
	if utils.IsSimEnabled() {
		return 2 * time.Second
	}
	return 30 * time.Second
}()

type responseCache struct {
	resp *amdgpu.GPUGetResponse
	ts   time.Time
}

// Cache fields for GPUAgentClient
type gpuCache struct {
	sync.RWMutex
	lastCperResponse  *amdgpu.GPUCPERGetResponse
	lastCperTimestamp time.Time
	// metricsCache: config-filtered read; npdCache: /gpumetrics read (process skipped)
	metricsCache responseCache
	npdCache     responseCache
	gpuGetFilter *amdgpu.GPUGetFilter
}

// cper cache entry
type cperCacheEntry struct {
	entry     *amdgpu.CPEREntry
	timestamp time.Time
	hasTS     bool
}

// gpuMeta holds ID metadata for gpu fields for workload association and labeling without having to fetch from hardware repeatedly
type GPUIDMeta struct {
	GPUID      string // key
	NodeID     string
	CardID     string
	RenderID   string
	PCIeBusId  string
	DeviceName string
	DRAKey     string
	UUID       string
	HIPID      string // amdsmi HIP_ID, "" when the KFD node id is unknown
}

// hrGPUSnap is the immutable subscribe-time GPU snapshot shared by the high-res
// label-cache tickers; swapped wholesale via atomic.Pointer, never mutated in place.
type hrGPUSnap struct {
	gpus         []*amdgpu.GPU
	partitionMap map[string]*amdgpu.GPU
}

type GPUAgentGPUClient struct {
	sync.Mutex
	// pullMu: write-held while a pull refresh resets and refills the GPU
	// gauges; read-held while /metrics builds descriptors from them
	pullMu                sync.RWMutex
	storeKeys             map[string]struct{} // rows written by the last pull
	metrics               *GpuMetrics         // client specific metrics
	enableAfidMetrics     bool
	enableProfileMetrics  bool
	gpuclient             amdgpu.GPUSvcClient
	watchclient           amdgpu.GPUWatchSvcClient
	evtclient             amdgpu.EventSvcClient
	rocpclient            *rocprofiler.ROCProfilerClient
	gpuHandler            *GPUAgentClient
	staticHostLabels      map[string]string
	fsysDeviceHandler     *fsysdevice.FsysDevice
	healthState           map[string]*metricssvc.GPUState
	mockEccField          map[string]map[string]uint32 // gpuid->fields->count
	gCache                *gpuCache
	gpuGetCacheTTL        time.Duration
	exportLabels          map[string]bool
	exportFieldMap        map[string]bool // all upper case keys
	fieldMetricsMap       map[string]FieldMeta
	gpuSelectorMap        map[int]bool
	customLabelMap        map[string]string
	extraPodLabelsMap     map[string]string
	allowedCustomLabels   []string
	k8PodInfoMap          map[string]types.K8sPodInfo
	nodeHealthLabellerCfg *utils.NodeHealthLabellerConfig
	gpuIDMap              map[string]GPUIDMeta // populate once at boot time
	gpuIDMapMu            sync.RWMutex         // guards gpuIDMap: profiler label-cache reads race the boot populate
	exportFieldMapMu      sync.RWMutex         // guards exportFieldMap: high-res/profiler readers race config reload
	labelMapMu            sync.RWMutex         // guards customLabelMap/staticHostLabels/exportLabels/extraPodLabelsMap/k8PodInfoMap: label-cache readers race config reload
	fl                    *fieldLogger
	podInfoEnabled        bool
	// hrLabelsByUUID / hrGPUIDByUUID cache the static Prometheus label set and
	// the ga.fl key (GPU instance index) per GPU UUID, built once at
	// high-resolution stream start; GPUWatch snapshots carry only GPU-id +
	// attr values, so both come from these caches.
	hrLabelsByUUID map[string]prometheus.Labels
	hrGPUIDByUUID  map[string]string
	// hrSnapshot: subscribe-time GPU snapshot the label caches reuse so the watcher
	// stays the sole amd-smi caller. Atomic: StartHighRes swaps it on re-subscribe
	// while both label-cache tickers read it.
	hrSnapshot atomic.Pointer[hrGPUSnap]
	// hrWLCache keeps the stream's per-UUID label set (incl. dynamic workload
	// labels) fresh off the stream hot path; only built/read in high-res mode.
	hrWLCache *workloadLabelCache
	// hrWLCancel stops the current hrWLCache goroutine. The high-res feed runs a
	// reconnect loop; each (re)connect replaces the workload-label cache, so the
	// prior one is cancelled first to avoid a goroutine leak / duplicate refresher.
	hrWLCancel context.CancelFunc
	// wlSource is the shared workload source, created on first use;
	// wlInterval overrides its poll interval (0: default).
	wlSource   atomic.Pointer[workloadSource]
	wlInterval time.Duration
	// labelInputGen bumps (under labelMapMu) when a non-workload label input
	// changes, so the label caches can skip rebuilds.
	labelInputGen atomic.Uint64
	// hrHotRebuilds counts rebuildHot calls (test observability).
	hrHotRebuilds atomic.Int64
	// pullWLSource is set only in non-high-res store-serving mode, where the
	// pull path reads workloads from the source's last snapshot.
	pullWLSource atomic.Pointer[workloadSource]

	// hrMu guards hrCancel. hrCancel cancels the high-resolution GPUWatch consumer
	// goroutine and is non-nil only while high-res is running. reconcileHighRes
	// (driven by InitConfigs on each config change) uses it as the running flag and
	// to tear the feed down — cancel the consumer and delete the GPUWatch object —
	// on a high-res→non-high-res transition, releasing gpuagent's SMI/KFD hold.
	// Close() does the same on shutdown.
	hrMu     sync.Mutex
	hrCancel context.CancelFunc
	// hrDone is closed by the high-res reconnect goroutine when it exits. teardown
	// cancels hrCancel then waits on hrDone, so the goroutine (sole owner of the
	// high-res connection state) is fully stopped before a subsequent enable spawns
	// a new one — no two reconnect goroutines ever touch that state concurrently.
	hrDone chan struct{}
	// hrPeriodRunning is the running feed's period in ms; guarded by hrMu.
	hrPeriodRunning uint32
	// hrFastMs is the fast period gpuagent accepted (1000 after a sub-second
	// rejection).
	hrFastMs atomic.Uint32
	// hrTierMs is the period last announced by signalHighResTier (0: off);
	// the diagnostic-tier log and event fire only on a change.
	hrTierMs uint32
	// hrEvents overrides the events singleton for the diagnostic-tier event
	// (tests); nil uses events.EmitWarning.
	hrEvents events.EventEmitter
	// hrHot is the per-GPU frame-apply cache, owned by the feed goroutine.
	hrHot *hrHotCache
	// exportFieldGen is bumped by initFieldConfig so the frame-apply pipeline
	// re-reads the field allowlist after a config reload.
	exportFieldGen atomic.Uint64

	// Profiler high-res stream (P7): owns the long-lived `rocpctl --stream` child in
	// high-res non-PTL mode, feeding gpu_prof_* into the store continuously. Guarded by
	// hrMu, symmetric with the GPUWatch feed. profStreamOn is read lock-free by the
	// slow-writer skip-mask, so it is atomic rather than hrMu-guarded.
	profStreamMgr        *rocprofiler.ProfilerStreamManager
	profLabelCache       *workloadLabelCache
	profLabelCancel      context.CancelFunc
	profStreamIntervalMs uint64
	profStreamFields     []string
	profStreamOn         atomic.Bool
	profStreamBinPath    string // rocpctl path (PATH-resolved); overridable for tests
	// profilerOneShotFetches counts one-shot rocpctl fetches actually issued by
	// getProfilerMetrics (test observability for the stream-owns-profiler skip).
	profilerOneShotFetches atomic.Int64

	computeNodeHealthState bool // Tracks the health state of the compute node
}

func NewGPUAgentGPUClient(gpuHandler *GPUAgentClient) (*GPUAgentGPUClient, error) {
	gpuClient := &GPUAgentGPUClient{
		nodeHealthLabellerCfg: &utils.NodeHealthLabellerConfig{
			LabelPrefix: globals.GPUHealthLabelPrefix,
		},
		allowedCustomLabels: []string{
			exportermetrics.MetricLabel_CLUSTER_NAME.String(),
		},
		exportLabels:    make(map[string]bool),
		exportFieldMap:  make(map[string]bool),
		fieldMetricsMap: make(map[string]FieldMeta),
		gpuSelectorMap:  make(map[int]bool),
		gCache:          &gpuCache{},
		gpuGetCacheTTL:  gpuHandler.gpuGetCacheTTL,
		gpuHandler:      gpuHandler,
		fl:              gpuHandler.fl,
		gpuIDMap:        make(map[string]GPUIDMeta),
	}
	gpuClient.profStreamBinPath = resolveRocpctlPath()
	gpuClient.rocpclient = rocprofiler.NewRocProfilerClient("rocpclient")
	gpuClient.rocpclient.SetEventEmitter(func(ctx context.Context, reason, msg string) {
		events.EmitWarning(ctx, events.ProfilerDisabled, msg)
	})
	gpuClient.fsysDeviceHandler = fsysdevice.GetFsysDeviceHandler()
	gpuClient.healthState = make(map[string]*metricssvc.GPUState)
	gpuClient.mockEccField = make(map[string]map[string]uint32)

	if gpuHandler.enableSriov {
		logger.Log.Printf("profiler is disabled on sriov deployment")
		gpuClient.enableProfileMetrics = false
	} else {
		gpuClient.enableProfileMetrics = true
	}

	return gpuClient, nil
}

func (ga *GPUAgentGPUClient) Close() {
	// Tear down the high-resolution feed first: cancel the consumer and delete the
	// GPUWatch object so gpuagent does not keep the watcher/SMI hold after shutdown.
	ga.teardownHighRes()
	// Stop the profiler stream child (SIGTERM→SIGKILL its process group) so no
	// orphaned rocpctl survives the exporter.
	ga.teardownProfilerStream()
	if ga.rocpclient != nil {
		logger.Log.Printf("gpuagent rocp reset connection")
		ga.rocpclient.ResetFailureCount()
	}
}

// StopServices gracefully stops the high-res GPUWatch feed and the profiler
// stream (both wait for their goroutines to exit) so neither writes the store
// while a config reload rebuilds label/field maps. Idempotent — a no-op when
// nothing is running. Unlike Close() it does not touch the gRPC connection, so
// the reload can re-read config and restart the services on the same client.
func (ga *GPUAgentGPUClient) StopServices() {
	ga.teardownHighRes()
	ga.teardownProfilerStream()
}

// initialStorePopulate seeds the snapshot store with one pull-path GPUGet before
// the high-res feed (re)starts, so /metrics serves a full snapshot immediately on
// (re)load and the feed only has to apply deltas. No-op outside high-res
// store-serving mode (the pull path reads per scrape there). Runs with services
// stopped (see StopServices), so there is no concurrent store writer.
func (ga *GPUAgentGPUClient) initialStorePopulate() {
	if !ga.useHighResStoreServing() {
		return
	}
	ctx := ga.gpuHandler.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ga.getMetricsAll(ctx); err != nil {
		logger.Log.Printf("high-res initial baseline GPUGet failed: %v", err)
		return
	}
	// Seed every family so watch-covered fields are present before the first stream
	// tick; the feed overwrites them on its first apply. gpu_afid_errors is skipped:
	// it is not a watcher attr and is not served in high-res, so it would otherwise
	// linger as a stale boot value.
	afidField := strings.ToLower(exportermetrics.GPUMetricField_GPU_AFID_ERRORS.String())
	skip := func(field string) bool { return field == afidField }
	if store := ga.gpuHandler.mh.GetStore(); store != nil {
		if _, err := ga.mirrorGPUFamiliesToStore(store, skip); err != nil {
			logger.Log.Printf("high-res initial store mirror failed: %v", err)
		}
	}
}

func (ga *GPUAgentGPUClient) InitPodExtraLabels(config *exportermetrics.GPUMetricConfig) {
	// extraPodLabelsMap and k8PodInfoMap are read under labelMapMu.RLock by
	// populateLabelsFromGPU, which the high-res workload-label cache ticker drives
	// concurrently with this reload-time rebuild; guard the writes so they cannot race.
	ga.labelMapMu.Lock()
	defer ga.labelMapMu.Unlock()
	ga.labelInputGen.Add(1)
	// initialize pod labels maps
	ga.k8PodInfoMap = make(map[string]types.K8sPodInfo)
	if config != nil {
		ga.extraPodLabelsMap = utils.NormalizeExtraPodLabels(config.GetExtraPodLabels())
		if len(ga.extraPodLabelsMap) > 0 {
			ga.podInfoEnabled = true
		}
	}
	logger.Log.Printf("export-labels updated to %v", ga.extraPodLabelsMap)
}

func (ga *GPUAgentGPUClient) InitClients() error {
	conn := ga.gpuHandler.GetGRPCConnection()
	if conn == nil {
		return fmt.Errorf("grpc connection is nil")
	}
	ga.gpuclient = amdgpu.NewGPUSvcClient(conn)
	ga.watchclient = amdgpu.NewGPUWatchSvcClient(conn)
	ga.evtclient = amdgpu.NewEventSvcClient(conn)
	return nil
}

func (ga *GPUAgentGPUClient) initGPUMetadata(gpus []*amdgpu.GPU) {
	logger.Debugf("Initializing GPU metadata for %d GPUs", len(gpus))
	ga.gpuIDMapMu.Lock()
	defer ga.gpuIDMapMu.Unlock()
	changed := false
	defer func() {
		// gpuIDMap feeds workload matching in the label caches: a content
		// change must rebuild them even when workloads are unchanged.
		if changed {
			ga.labelInputGen.Add(1)
		}
	}()
	// amdsmi numbers HIP_ID from the smallest GPU KFD node id. KFD node 0 is
	// always a CPU node, so a GPU NodeId of 0 means unknown (e.g. no KFD).
	var minNodeID uint32
	for _, gpu := range gpus {
		if id := gpu.GetStatus().GetNodeId(); id != 0 && (minNodeID == 0 || id < minNodeID) {
			minNodeID = id
		}
	}
	for _, gpu := range gpus {
		gpuID := fmt.Sprintf("%v", getGPUInstanceID(gpu))
		renderID := getGPURenderId(gpu)
		deviceName, _ := ga.fsysDeviceHandler.GetDeviceNameFromRenderID(renderID)
		cardID := getGPUCardId(gpu)
		pciBusID := getPCIeBusID(gpu)
		guid, _ := uuid.FromBytes(gpu.Spec.Id)
		guuidStr := guid.String()
		hipID := ""
		if id := gpu.GetStatus().GetNodeId(); id != 0 {
			hipID = fmt.Sprintf("%v", id-minNodeID)
		}
		gpuIDMeta := GPUIDMeta{
			GPUID:      gpuID,
			NodeID:     getGPUNodeId(gpu),
			CardID:     cardID,
			RenderID:   renderID,
			PCIeBusId:  pciBusID,
			DeviceName: deviceName,
			DRAKey:     utils.GetDRAKey(cardID, renderID),
			UUID:       guuidStr,
			HIPID:      hipID,
		}
		if old, ok := ga.gpuIDMap[gpuID]; !ok || old != gpuIDMeta {
			changed = true
		}
		ga.gpuIDMap[gpuID] = gpuIDMeta
	}
}

func (ga *GPUAgentGPUClient) GetGPUMeta(gpuID string) (*GPUIDMeta, error) {
	ga.gpuIDMapMu.RLock()
	gpuMeta, exists := ga.gpuIDMap[gpuID]
	ga.gpuIDMapMu.RUnlock()
	if !exists {
		logger.Debugf("GPU metadata not found for GPU ID: %s", gpuID)
		return nil, fmt.Errorf("GPU metadata not found for GPU ID: %s", gpuID)
	}
	return &gpuMeta, nil
}

// setK8PodInfoMap stores the per-scrape pod info under labelMapMu and bumps
// labelInputGen only on a content change (this runs on every scrape).
func (ga *GPUAgentGPUClient) setK8PodInfoMap(podInfo map[string]types.K8sPodInfo) {
	ga.labelMapMu.Lock()
	defer ga.labelMapMu.Unlock()
	if !reflect.DeepEqual(ga.k8PodInfoMap, podInfo) {
		ga.labelInputGen.Add(1)
	}
	ga.k8PodInfoMap = podInfo
}

func (ga *GPUAgentGPUClient) PopulateStaticHostLabels() error {
	ga.labelMapMu.Lock()
	defer ga.labelMapMu.Unlock()
	ga.labelInputGen.Add(1)
	ga.staticHostLabels = map[string]string{}
	hostname, err := utils.GetHostName()
	if err != nil {
		return err
	}
	logger.Infof("hostame %v", hostname)
	ga.staticHostLabels[exportermetrics.MetricLabel_HOSTNAME.String()] = hostname
	return nil
}

// make it easy to parse from json
func (ga *GPUAgentGPUClient) getProfilerMetrics(ctx context.Context) (map[string]map[string]float64, error) {
	gpuMetrics := make(map[string]map[string]float64)
	// stop exporting fields when disabled
	if !ga.isProfilerEnabled() {
		return gpuMetrics, nil
	}
	// High-res profiler stream owns gpu_prof_* in this mode: skip the one-shot
	// rocpctl exec so two rocpctl processes never open rocprofiler counter contexts
	// on the same GPU (HW contention) and the shared rocpclient failure counter is
	// not poisoned. profStreamOn==false keeps this byte-identical to the per-scrape /
	// non-high-res / PTL path.
	if ga.profStreamOn.Load() {
		return gpuMetrics, nil
	}
	ga.profilerOneShotFetches.Add(1)
	gpuProfiler, err := ga.rocpclient.GetMetrics(ctx)
	if err != nil {
		return gpuMetrics, err
	}
	for _, gpu := range gpuProfiler.GpuMetrics {
		gpuMetric := make(map[string]float64)
		for _, m := range gpu.Metrics {
			gpuMetric[m.Field] = strDoubleToFloat(m.Value)
		}
		gpuMetrics[gpu.DrmRenderId] = gpuMetric
	}
	return gpuMetrics, nil
}

func (ga *GPUAgentGPUClient) isProfilerEnabled() bool {
	if !ga.gpuHandler.enableGPUMonitoring {
		// gpu monitoring is disabled
		return false
	}
	if ga.rocpclient == nil || !ga.enableProfileMetrics {
		// profiler is disabled either at boot time or through configmap
		return false
	}
	if ga.rocpclient.IsDisabledOnFailure() {
		return false
	}
	return true
}

func (ga *GPUAgentGPUClient) getMetricsAll(ctx context.Context) error {
	if !ga.isActive() {
		// nolint
		_ = ga.InitClients()
	}
	// High-resolution mode still serves /metrics from a per-scrape GPUGet: the
	// 1 s binary stream is the high-frequency path, while Prometheus scrapes are
	// infrequent, so the pull path populates the registry here (the stream path,
	// applyWatchSnapshot, deliberately never touches the registry). Reset +
	// refill run under prometheusMiddlewareMu, so the scrape stays consistent.
	// GPUGet must complete before rocpctl starts: rocpctl wakes every GPU, so an
	// overlapping GPUGet reports inflated idle gfx activity, clocks and power.
	resp, partitionMap, err := ga.getGPUs(ga.gCache.gpuGetFilter, &ga.gCache.metricsCache)
	if err != nil {
		return err
	}
	if resp != nil && resp.ApiStatus != 0 {
		logger.Errorf("resp status :%v", resp.ApiStatus)
		return fmt.Errorf("%v", resp.ApiStatus)
	}

	type profilerResult struct {
		metrics map[string]map[string]float64
		err     error
	}
	profilerChan := make(chan profilerResult, 1)

	go func() {
		pmetrics, err := ga.getProfilerMetrics(ctx)
		if err != nil {
			//continue as this may not be available at this time
			pmetrics = nil
		}
		profilerChan <- profilerResult{metrics: pmetrics, err: err}
	}()
	cper, err := ga.getLatestCPER()
	if err != nil {
		logger.Debugf("getLatestCPER failed with err : %v", err)
		cper = nil
	}
	// Flag-on non-high-res store-serving reads workloads from the async cache so
	// the scheduler fetch (which can block on K8s/slurm) stays off the scrape hot
	// path; labels become <=refresh-interval stale, matching the high-res stream.
	// The cache is nil in flag-off/legacy mode and briefly before its first seed;
	// both fall back to the synchronous per-scrape fetch, so flag-off /metrics is
	// byte-identical.
	var wls map[string]scheduler.Workload
	if src := ga.pullWLSource.Load(); src != nil {
		var ok bool
		if wls, ok = src.lastGood(); !ok {
			wls, _ = ga.gpuHandler.ListWorkloads()
		}
	} else {
		wls, _ = ga.gpuHandler.ListWorkloads()
	}

	// Wait for profiler metrics to complete, but respect request cancellation
	var profResult profilerResult
	select {
	case profResult = <-profilerChan:
	case <-ctx.Done():
		logger.Log.Printf("profiler fetch cancelled by context: %v", ctx.Err())
		return ctx.Err()
	}
	// select picks randomly when both cases are ready, so re-check the context
	// to return promptly on cancellation instead of proceeding with the result.
	if err := ctx.Err(); err != nil {
		logger.Log.Printf("profiler fetch cancelled by context: %v", err)
		return err
	}
	pmetrics := profResult.metrics

	podInfo, err := ga.FetchPodInfoForNode()
	if err != nil {
		logger.Errorf("FetchPodInfoForNode failed with err : %v", err)
	}
	// k8PodInfoMap is read under labelMapMu.RLock by populateLabelsFromGPU, which
	// the high-res workload-label ticker drives concurrently; guard the write.
	ga.setK8PodInfoMap(podInfo)

	// after the early returns: dropStaleGPUTelemetry needs the last rows on failure
	_ = ga.ResetMetrics()
	nonGpuLabels := ga.populateLabelsFromGPU(nil, nil, nil)
	ga.metrics.gpuNodesTotal.With(nonGpuLabels).Set(float64(len(resp.Response)))
	for _, gpu := range resp.Response {
		var gpuProfMetrics map[string]float64
		// if available use the data
		if pmetrics != nil {
			gpuid := getGPURenderId(gpu)
			//nolint
			gpuProfMetrics, _ = pmetrics[gpuid]
		}
		ga.updateGPUInfoToMetrics(wls, gpu, partitionMap, gpuProfMetrics, cper)
	}

	return nil
}

// IsActive returns true if the client is initialized and active
func (ga *GPUAgentGPUClient) isActive() bool {
	return ga.gpuclient != nil && ga.evtclient != nil
}

// FetchPodInfoForNode fetches pod labels for all pods running on this node
func (ga *GPUAgentGPUClient) FetchPodInfoForNode() (map[string]types.K8sPodInfo, error) {
	if !ga.gpuHandler.enabledK8sApi {
		return nil, nil
	}
	k8sSchedClient := ga.gpuHandler.GetK8sApiClient()
	if k8sSchedClient == nil {
		return nil, fmt.Errorf("k8s scheduler client is nil")
	}
	listMap := make(map[string]types.K8sPodInfo)
	if ga.gpuHandler.enabledK8sApi && ga.podInfoEnabled {
		return k8sSchedClient.GetAllPods()
	}
	return listMap, nil
}

// GetContext returns the context
func (ga *GPUAgentGPUClient) GetContext() context.Context {
	ctx := ga.gpuHandler.GetContext()
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// cacheRead serves the given slot within gpuGetCacheTTL, else issues a GPUGet with
// the given filter and refreshes that slot.
func (ga *GPUAgentGPUClient) cacheRead(filter *amdgpu.GPUGetFilter, c *responseCache) (*amdgpu.GPUGetResponse, error) {
	now := time.Now()

	// First try fast path with RLock
	ga.gCache.RLock()
	if ga.gpuGetCacheTTL > 0 && c.resp != nil && now.Sub(c.ts) < ga.gpuGetCacheTTL {
		res := c.resp
		ga.gCache.RUnlock()
		logger.Debug("returning metrics from cache")
		return res, nil
	}
	ga.gCache.RUnlock()

	// Acquire full Lock to update cache
	ga.gCache.Lock()
	defer ga.gCache.Unlock()

	// Check again after acquiring Lock to handle the case where another goroutine has already updated the cache
	if ga.gpuGetCacheTTL > 0 && c.resp != nil && time.Since(c.ts) < ga.gpuGetCacheTTL {
		logger.Debug("returning metrics from cache (after double-check)")
		return c.resp, nil
	}

	// Perform query and update cache
	ctx, cancel := context.WithTimeout(ga.GetContext(), queryTimeout)
	defer cancel()

	res, err := ga.gpuclient.GPUGet(ctx, &amdgpu.GPUGetRequest{Filter: filter})
	c.ts = time.Now()
	if err == nil {
		c.resp = res
	} else {
		c.resp = nil
	}
	return res, err
}

// anyGroupFieldEnabled reports whether any field in the named group is enabled.
func (ga *GPUAgentGPUClient) anyGroupFieldEnabled(group string) bool {
	for _, f := range gpuGetFilterGroups[group] {
		if ga.getExporterFieldState(f.String()) {
			return true
		}
	}
	for _, prefix := range gpuGetFilterGroupPrefixes[group] {
		for name, enabled := range ga.exportFieldMap {
			if enabled && strings.HasPrefix(name, prefix) {
				return true
			}
		}
	}
	return false
}

// buildGPUGetFilter derives a GPUGetFilter from the enabled config so gpuagent
// skips server-side collectors no configured metric needs. ECC and PCIe status
// are never skipped because health validation consumes them. Computed once per
// config reload (InitConfigs) and cached, not rebuilt on every GPUGet.
func (ga *GPUAgentGPUClient) buildGPUGetFilter() *amdgpu.GPUGetFilter {
	processNeeded := ga.exportLabels[exportermetrics.GPUMetricLabel_KFD_PROCESS_ID.String()] ||
		ga.getExporterFieldState(exportermetrics.GPUMetricField_GPU_PROCESS_CU_OCCUPANCY.String())
	xgmiNeeded := ga.anyGroupFieldEnabled("xgmi")
	return &amdgpu.GPUGetFilter{
		SkipClockStatus:    !ga.anyGroupFieldEnabled("clock"),
		SkipXGMIStatus:     !xgmiNeeded,
		SkipProcessStatus:  !processNeeded,
		SkipVRAMUsageStats: !ga.anyGroupFieldEnabled("vramUsage"),
		SkipViolationStats: !ga.anyGroupFieldEnabled("violation"),
		SkipPCIeStats:      !ga.anyGroupFieldEnabled("pcieStats"),
		SkipXGMIStats:      !xgmiNeeded,
		SkipActivityStats:  !ga.anyGroupFieldEnabled("activity"),
	}
}

// cacheCperRead returns cached CPER data, or nil if the background refresh
// has not yet populated the cache. Never blocks on a live gRPC call.
func (ga *GPUAgentGPUClient) cacheCperRead() (*amdgpu.GPUCPERGetResponse, error) {
	ga.gCache.RLock()
	defer ga.gCache.RUnlock()
	return ga.gCache.lastCperResponse, nil
}

// startCperRefresh keeps the CPER cache warm via a background goroutine.
func (ga *GPUAgentGPUClient) startCperRefresh(ctx context.Context) {
	go func() {
		logger.Infof("CPER background refresh goroutine started (interval=%v, timeout=%v)",
			cperRefreshInterval, cperQueryTimeout)
		ga.refreshCperCache()

		ticker := time.NewTicker(cperRefreshInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				logger.Infof("CPER background refresh goroutine exiting: context done (%v)", ctx.Err())
				return
			case <-ticker.C:
				ga.refreshCperCache()
			}
		}
	}()
}

func (ga *GPUAgentGPUClient) refreshCperCache() {
	// In high-res store-serving mode the running watcher must be the sole amd-smi
	// caller: a concurrent CPER amd-smi read here would race it and UAF the
	// single-threaded amd-smi library. Skip the discrete refresh while high-res is
	// active (CPER follows the watcher data flow in that mode); getGPUCPER runs only
	// outside high-res, or during init while the watcher is stopped.
	if ga.useHighResStoreServing() {
		return
	}
	res, err := ga.getGPUCPER("")
	ga.gCache.Lock()
	defer ga.gCache.Unlock()
	if err == nil {
		ga.gCache.lastCperResponse = res
	} else {
		logger.Debugf("CPER background refresh failed: %v", err)
	}
	ga.gCache.lastCperTimestamp = time.Now()
}

func parseCPERRecordTimestamp(record *amdgpu.CPEREntry) (time.Time, bool) {
	ts := record.GetTimestamp()
	if ts == "" {
		return time.Time{}, false
	}
	// Parse in local zone: producers format with time.Now() (local wall-clock).
	parsed, err := time.ParseInLocation(cperTimestampLayout, ts, time.Local)
	if err != nil {
		return time.Time{}, false
	}
	return parsed, true
}

// latestCPERPerGPU returns the most recent CPER entry per GPU UUID from a CPER response.
func latestCPERPerGPU(gpuCpers *amdgpu.GPUCPERGetResponse) map[string]*amdgpu.CPEREntry {
	if gpuCpers == nil {
		return nil
	}

	latestCPER := make(map[string]*cperCacheEntry)

	for _, c := range gpuCpers.CPER {
		gpuuid := utils.UUIDToString(c.GPU)

		for _, record := range c.CPEREntry {
			currentTS, ok := parseCPERRecordTimestamp(record)
			if !ok {
				logger.Errorf("failed to parse CPER timestamp for RecordId=%v TimeStamp=%v", record.GetRecordId(), record.GetTimestamp())
			}

			candidate := &cperCacheEntry{entry: record, timestamp: currentTS, hasTS: ok}
			existing, exists := latestCPER[gpuuid]
			// Keep records with unparseable timestamps as a fallback so a fatal
			// entry is never silently dropped: a timestamped record supersedes
			// an untimestamped one, timestamped records compare by recency, and
			// untimestamped records fall back to last-seen.
			switch {
			case !exists:
				latestCPER[gpuuid] = candidate
			case ok && (!existing.hasTS || currentTS.After(existing.timestamp)):
				latestCPER[gpuuid] = candidate
			case !ok && !existing.hasTS:
				latestCPER[gpuuid] = candidate
			}
		}
	}

	result := make(map[string]*amdgpu.CPEREntry, len(latestCPER))
	for gpuuid, cacheEntry := range latestCPER {
		result[gpuuid] = cacheEntry.entry
	}
	return result
}

// getLatestCPER fetches the latest CPER entry per GPU from the cached CPER data
func (ga *GPUAgentGPUClient) getLatestCPER() (map[string]*amdgpu.CPEREntry, error) {
	// skip if afid metrics are disabled - saves time on fetching CPER data
	if !ga.enableAfidMetrics {
		return nil, nil
	}
	gpuCpers, err := ga.cacheCperRead()
	if err != nil {
		return nil, err
	}
	if gpuCpers == nil {
		return nil, nil
	}
	if gpuCpers.ApiStatus != 0 {
		logger.Errorf("CPER resp status :%v", gpuCpers.ApiStatus)
		return nil, fmt.Errorf("%v", gpuCpers.ApiStatus)
	}

	return latestCPERPerGPU(gpuCpers), nil
}

// getGPUs issues a GPUGet with the given filter (cached in the given slot) and
// returns the response plus a map of partitioned-GPU parents.
func (ga *GPUAgentGPUClient) getGPUs(filter *amdgpu.GPUGetFilter, c *responseCache) (*amdgpu.GPUGetResponse, map[string]*amdgpu.GPU, error) {
	res, err := ga.cacheRead(filter, c)
	if err != nil {
		return nil, nil, err
	}
	nres := &amdgpu.GPUGetResponse{
		ApiStatus: res.ApiStatus,
		Response:  []*amdgpu.GPU{},
		ErrorCode: res.ErrorCode,
	}
	partitionMap := make(map[string]*amdgpu.GPU)
	for _, gpu := range res.Response {
		if gpu.Status.PCIeStatus != nil {
			gpuPcieAddr := strings.ToLower(gpu.Status.PCIeStatus.PCIeBusId)
			pcieBaseAddr := utils.GetPCIeBaseAddress(gpuPcieAddr)
			// parent gpu map is created only for partitioned gpu
			if (pcieBaseAddr != gpuPcieAddr) && (gpu.Status.GetPartitionId() == 0) {
				partitionMap[pcieBaseAddr] = gpu
			}
		}
		nres.Response = append(nres.Response, gpu)
	}
	return nres, partitionMap, err
}

func (ga *GPUAgentGPUClient) getEvents(severity amdgpu.EventSeverity) (*amdgpu.EventResponse, error) {
	req := &amdgpu.EventRequest{}
	if severity != amdgpu.EventSeverity_EVENT_SEVERITY_NONE {
		req.Filter = &amdgpu.EventFilter{
			Filter: &amdgpu.EventFilter_MatchAttrs{
				MatchAttrs: &amdgpu.EventMatchAttrs{
					Severity: severity,
				},
			},
		}
	}
	// Bound timeout so a slow gpuagent does not block the /metrics handler indefinitely.
	ctx, cancel := context.WithTimeout(ga.GetContext(), queryTimeout)
	defer cancel()
	res, err := ga.evtclient.EventGet(ctx, req)
	return res, err
}

func (ga *GPUAgentGPUClient) getGPUCPER(severity string) (*amdgpu.GPUCPERGetResponse, error) {
	if !utils.IsCperEnabled() {
		return &amdgpu.GPUCPERGetResponse{}, nil
	}
	if utils.IsMockCperEnabled() {
		return utils.GetCperRecords()
	}
	ctx, cancel := context.WithTimeout(ga.GetContext(), cperQueryTimeout)
	defer cancel()

	req := &amdgpu.GPUCPERGetRequest{}
	if severity != "" {
		if sevId, ok := amdgpu.CPERSeverity_value[strings.ToUpper(severity)]; ok {
			req.Severity = amdgpu.CPERSeverity(sevId)
		} else {
			logger.Errorf("invalid severity value %v. fetching all cper records", severity)
		}
	}
	res, err := ga.gpuclient.GPUCPERGet(ctx, req)
	if err != nil {
		return nil, err
	}

	return res, nil
}

func (ga *GPUAgentGPUClient) sendNodeLabelUpdate() error {
	if !ga.gpuHandler.enabledK8sApi {
		return nil
	}
	// send update to label , reconnect logic tbd
	nodeName := utils.GetNodeName()
	if nodeName == "" {
		logger.Errorf("error getting node name on k8s deployment, skip label update")
		return fmt.Errorf("node name not found")
	}
	gpuHealthStates := make(map[string]string)
	ga.Lock()
	hss := ga.GetHealthState()
	ga.Unlock()
	for gpuid, hs := range hss {
		if hs.Health == strings.ToLower(metricssvc.GPUHealth_HEALTHY.String()) {
			continue // skip healthy state
		}
		gpuHealthStates[gpuid] = hs.Health
	}

	k8sClient := ga.gpuHandler.GetK8sApiClient()
	if k8sClient != nil {
		_ = k8sClient.UpdateHealthLabel(ga.nodeHealthLabellerCfg, nodeName, gpuHealthStates)
	}
	return nil
}

func (ga *GPUAgentGPUClient) GetHealthState() map[string]*metricssvc.GPUState {
	return ga.healthState
}
