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
	"context"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/ROCm/device-metrics-exporter/pkg/amdgpu/gen/amdgpu"
	"github.com/ROCm/device-metrics-exporter/pkg/events"
	"github.com/ROCm/device-metrics-exporter/pkg/exporter/gen/exportermetrics"
	"github.com/ROCm/device-metrics-exporter/pkg/exporter/gen/metricssvc"
	"github.com/ROCm/device-metrics-exporter/pkg/exporter/globals"
	"github.com/ROCm/device-metrics-exporter/pkg/exporter/logger"
	"github.com/ROCm/device-metrics-exporter/pkg/exporter/parserutil"
	"github.com/ROCm/device-metrics-exporter/pkg/exporter/scheduler"
	"github.com/ROCm/device-metrics-exporter/pkg/exporter/utils"
)

// local variables
var (
	gpuMandatoryLables = []string{
		exportermetrics.GPUMetricLabel_GPU_ID.String(),
		exportermetrics.MetricLabel_CARD_MODEL.String(),
		exportermetrics.GPUMetricLabel_GPU_PARTITION_ID.String(),
		exportermetrics.GPUMetricLabel_GPU_COMPUTE_PARTITION_TYPE.String(),
		exportermetrics.GPUMetricLabel_GPU_MEMORY_PARTITION_TYPE.String(),
		exportermetrics.GPUMetricLabel_DEPLOYMENT_MODE.String(),
		exportermetrics.MetricLabel_SERIAL_NUMBER.String(),
		exportermetrics.MetricLabel_POD.String(),
		exportermetrics.MetricLabel_NAMESPACE.String(),
		exportermetrics.MetricLabel_CONTAINER.String(),
		exportermetrics.MetricLabel_JOB_ID.String(),
		exportermetrics.MetricLabel_JOB_USER.String(),
		exportermetrics.MetricLabel_JOB_PARTITION.String(),
		exportermetrics.MetricLabel_JOB_ACCOUNT.String(),
		exportermetrics.MetricLabel_HOSTNAME.String(),
	}
)

const (
	// starting and ending should align with Profiler Metrics block of enums
	// from exporterconfig.proto
	profilerStarIndex int32 = 801
	profilerEndIndex  int32 = 1200
)

type GpuMetrics struct {
	gpuNodesTotal              prometheus.GaugeVec
	gpuPackagePower            prometheus.GaugeVec
	gpuAvgPkgPower             prometheus.GaugeVec
	gpuUbbPower                prometheus.GaugeVec
	gpuEdgeTemp                prometheus.GaugeVec
	gpuJunctionTemp            prometheus.GaugeVec
	gpuMemoryTemp              prometheus.GaugeVec
	gpuHBMTemp                 prometheus.GaugeVec
	gpuGFXActivity             prometheus.GaugeVec
	gpuUMCActivity             prometheus.GaugeVec
	gpuMMAActivity             prometheus.GaugeVec
	gpuVCNActivity             prometheus.GaugeVec
	gpuJPEGActivity            prometheus.GaugeVec
	gpuVoltage                 prometheus.GaugeVec
	gpuGFXVoltage              prometheus.GaugeVec
	gpuMemVoltage              prometheus.GaugeVec
	gpuPCIeSpeed               prometheus.GaugeVec
	gpuPCIeMaxSpeed            prometheus.GaugeVec
	gpuPCIeBandwidth           prometheus.GaugeVec
	gpuEnergyConsumed          prometheus.GaugeVec
	gpuPCIeReplayCount         prometheus.GaugeVec
	gpuPCIeRecoveryCount       prometheus.GaugeVec
	gpuPCIeReplayRolloverCount prometheus.GaugeVec
	gpuPCIeNACKSentCount       prometheus.GaugeVec
	gpuPCIeNACKReceivedCount   prometheus.GaugeVec
	gpuClock                   prometheus.GaugeVec
	gpuMinClock                prometheus.GaugeVec
	gpuMaxClock                prometheus.GaugeVec
	gpuPowerUsage              prometheus.GaugeVec
	gpuVramMaxBandwidth        prometheus.GaugeVec

	gpuEccCorrectTotal      prometheus.GaugeVec
	gpuEccUncorrectTotal    prometheus.GaugeVec
	gpuEccCorrectSDMA       prometheus.GaugeVec
	gpuEccUncorrectSDMA     prometheus.GaugeVec
	gpuEccCorrectGFX        prometheus.GaugeVec
	gpuEccUncorrectGFX      prometheus.GaugeVec
	gpuEccCorrectMMHUB      prometheus.GaugeVec
	gpuEccUncorrectMMHUB    prometheus.GaugeVec
	gpuEccCorrectATHUB      prometheus.GaugeVec
	gpuEccUncorrectATHUB    prometheus.GaugeVec
	gpuEccCorrectBIF        prometheus.GaugeVec
	gpuEccUncorrectBIF      prometheus.GaugeVec
	gpuEccCorrectHDP        prometheus.GaugeVec
	gpuEccUncorrectHDP      prometheus.GaugeVec
	gpuEccCorrectXgmiWAFL   prometheus.GaugeVec
	gpuEccUncorrectXgmiWAFL prometheus.GaugeVec
	gpuEccCorrectDF         prometheus.GaugeVec
	gpuEccUncorrectDF       prometheus.GaugeVec
	gpuEccCorrectSMN        prometheus.GaugeVec
	gpuEccUncorrectSMN      prometheus.GaugeVec
	gpuEccCorrectSEM        prometheus.GaugeVec
	gpuEccUncorrectSEM      prometheus.GaugeVec
	gpuEccCorrectMP0        prometheus.GaugeVec
	gpuEccUncorrectMP0      prometheus.GaugeVec
	gpuEccCorrectMP1        prometheus.GaugeVec
	gpuEccUncorrectMP1      prometheus.GaugeVec
	gpuEccCorrectFUSE       prometheus.GaugeVec
	gpuEccUncorrectFUSE     prometheus.GaugeVec
	gpuEccCorrectUMC        prometheus.GaugeVec
	gpuEccUncorrectUMC      prometheus.GaugeVec
	xgmiNbrNopTx0           prometheus.GaugeVec
	xgmiNbrReqTx0           prometheus.GaugeVec
	xgmiNbrRespTx0          prometheus.GaugeVec
	xgmiNbrBeatsTx0         prometheus.GaugeVec
	xgmiNbrNopTx1           prometheus.GaugeVec
	xgmiNbrReqTx1           prometheus.GaugeVec
	xgmiNbrRespTx1          prometheus.GaugeVec
	xgmiNbrBeatsTx1         prometheus.GaugeVec
	xgmiNbrTxTput0          prometheus.GaugeVec
	xgmiNbrTxTput1          prometheus.GaugeVec
	xgmiNbrTxTput2          prometheus.GaugeVec
	xgmiNbrTxTput3          prometheus.GaugeVec
	xgmiNbrTxTput4          prometheus.GaugeVec
	xgmiNbrTxTput5          prometheus.GaugeVec

	gpuTotalVram prometheus.GaugeVec
	gpuUsedVram  prometheus.GaugeVec
	gpuFreeVram  prometheus.GaugeVec

	gpuTotalVisibleVram prometheus.GaugeVec
	gpuUsedVisibleVram  prometheus.GaugeVec
	gpuFreeVisibleVram  prometheus.GaugeVec

	gpuTotalGTT prometheus.GaugeVec
	gpuUsedGTT  prometheus.GaugeVec
	gpuFreeGTT  prometheus.GaugeVec

	gpuEccCorrectMCA   prometheus.GaugeVec
	gpuEccUncorrectMCA prometheus.GaugeVec

	gpuEccCorrectVCN   prometheus.GaugeVec
	gpuEccUncorrectVCN prometheus.GaugeVec

	gpuEccCorrectJPEG   prometheus.GaugeVec
	gpuEccUncorrectJPEG prometheus.GaugeVec

	gpuEccCorrectIH   prometheus.GaugeVec
	gpuEccUncorrectIH prometheus.GaugeVec

	gpuEccCorrectMPIO   prometheus.GaugeVec
	gpuEccUncorrectMPIO prometheus.GaugeVec

	// ECC Deferred Errors
	gpuEccDeferredTotal    prometheus.GaugeVec
	gpuEccDeferredSDMA     prometheus.GaugeVec
	gpuEccDeferredGFX      prometheus.GaugeVec
	gpuEccDeferredMMHUB    prometheus.GaugeVec
	gpuEccDeferredATHUB    prometheus.GaugeVec
	gpuEccDeferredBIF      prometheus.GaugeVec
	gpuEccDeferredHDP      prometheus.GaugeVec
	gpuEccDeferredXgmiWAFL prometheus.GaugeVec
	gpuEccDeferredDF       prometheus.GaugeVec
	gpuEccDeferredSMN      prometheus.GaugeVec
	gpuEccDeferredSEM      prometheus.GaugeVec
	gpuEccDeferredMP0      prometheus.GaugeVec
	gpuEccDeferredMP1      prometheus.GaugeVec
	gpuEccDeferredFUSE     prometheus.GaugeVec
	gpuEccDeferredUMC      prometheus.GaugeVec
	gpuEccDeferredMCA      prometheus.GaugeVec
	gpuEccDeferredVCN      prometheus.GaugeVec
	gpuEccDeferredJPEG     prometheus.GaugeVec
	gpuEccDeferredIH       prometheus.GaugeVec
	gpuEccDeferredMPIO     prometheus.GaugeVec

	gpuHealth prometheus.GaugeVec

	gpuXgmiLinkStatsRx prometheus.GaugeVec
	gpuXgmiLinkStatsTx prometheus.GaugeVec

	gpuCurrAccCtr                    prometheus.GaugeVec
	gpuProcHRA                       prometheus.GaugeVec
	gpuPPTRA                         prometheus.GaugeVec
	gpuSTRA                          prometheus.GaugeVec
	gpuVRTRA                         prometheus.GaugeVec
	gpuHBMTRA                        prometheus.GaugeVec
	gpuProcHRPercent                 prometheus.GaugeVec
	gpuPPTRPercent                   prometheus.GaugeVec
	gpuSTRPercent                    prometheus.GaugeVec
	gpuVRTRPercent                   prometheus.GaugeVec
	gpuHBMTRPercent                  prometheus.GaugeVec
	gpuGfxBelowHostLimitPowerAcc     prometheus.GaugeVec
	gpuGfxBelowHostLimitTHMAcc       prometheus.GaugeVec
	gpuGfxLowUtilizationAcc          prometheus.GaugeVec
	gpuGfxBelowHostLimitTotalAcc     prometheus.GaugeVec
	gpuGfxBelowHostLimitPowerPercent prometheus.GaugeVec
	gpuGfxBelowHostLimitTHMPercent   prometheus.GaugeVec
	gpuGfxLowUtilizationPercent      prometheus.GaugeVec
	gpuGfxBelowHostLimitTotalPercent prometheus.GaugeVec

	gpuGfxBusyInst  prometheus.GaugeVec
	gpuVcnBusyInst  prometheus.GaugeVec
	gpuJpegBusyInst prometheus.GaugeVec

	gpuPcieRx             prometheus.GaugeVec
	gpuPcieTx             prometheus.GaugeVec
	gpuPcieBidirBandwidth prometheus.GaugeVec
	gpuAfidErrors         prometheus.GaugeVec
	gpuProcessCuOcc       prometheus.GaugeVec

	// profiler metrics
	gpuGrbmGuiActivity               prometheus.GaugeVec
	gpuSqWaves                       prometheus.GaugeVec
	gpuGrbmCount                     prometheus.GaugeVec
	gpuCpcStatBusy                   prometheus.GaugeVec
	gpuCpcStatIdle                   prometheus.GaugeVec
	gpuCpcStatStall                  prometheus.GaugeVec
	gpuCpcTciuBusy                   prometheus.GaugeVec
	gpuCpcTciuIdle                   prometheus.GaugeVec
	gpuCpcUtcl2iuBusy                prometheus.GaugeVec
	gpuCpcUtcl2iuIdle                prometheus.GaugeVec
	gpuCpcUtcl2iuStall               prometheus.GaugeVec
	gpuCpcME1BusyForPacketDecode     prometheus.GaugeVec
	gpuCpcME1Dc0SpiBusy              prometheus.GaugeVec
	gpuCpcUtcl1StallOnTranslation    prometheus.GaugeVec
	gpuCpcAlwaysCount                prometheus.GaugeVec
	gpuCpcAdcValidChunkNotAvail      prometheus.GaugeVec
	gpuCpcAdcDispatchAllocDone       prometheus.GaugeVec
	gpuCpcAdcValidChunkEnd           prometheus.GaugeVec
	gpuCpcSynFifoFullLevel           prometheus.GaugeVec
	gpuCpcSynFifoFull                prometheus.GaugeVec
	gpuCpcGdBusy                     prometheus.GaugeVec
	gpuCpcTgSend                     prometheus.GaugeVec
	gpuCpcWalkNextChunk              prometheus.GaugeVec
	gpuCpcStalledBySe0Spi            prometheus.GaugeVec
	gpuCpcStalledBySe1Spi            prometheus.GaugeVec
	gpuCpcStalledBySe2Spi            prometheus.GaugeVec
	gpuCpcStalledBySe3Spi            prometheus.GaugeVec
	gpuCpcLteAll                     prometheus.GaugeVec
	gpuCpcSyncWrreqFifoBusy          prometheus.GaugeVec
	gpuCpcCaneBusy                   prometheus.GaugeVec
	gpuCpcCaneStall                  prometheus.GaugeVec
	gpuCpfCmpUtcl1StallOnTrnsalation prometheus.GaugeVec
	gpuCpfStatBusy                   prometheus.GaugeVec
	gpuCpfStatIdle                   prometheus.GaugeVec
	gpuCpfStatStall                  prometheus.GaugeVec
	gpuCpfStatTciuBusy               prometheus.GaugeVec
	gpuCpfStatTciuIdle               prometheus.GaugeVec
	gpuCpfStatTciuStall              prometheus.GaugeVec

	gpuGPUUtil             prometheus.GaugeVec
	gpuFetchSize           prometheus.GaugeVec
	gpuWriteSize           prometheus.GaugeVec
	gpuTotal16Ops          prometheus.GaugeVec
	gpuTotal32Ops          prometheus.GaugeVec
	gpuTotal64Ops          prometheus.GaugeVec
	gpuOccPercent          prometheus.GaugeVec
	gpuTensorActivePercent prometheus.GaugeVec
	gpuValuPipeIssueUtil   prometheus.GaugeVec
	gpuSMActive            prometheus.GaugeVec
	gpuOccElapsed          prometheus.GaugeVec
	gpuOccPerActiveCU      prometheus.GaugeVec
	gpuMeanOccPerCU        prometheus.GaugeVec
	gpuSimdActive          prometheus.GaugeVec
}

func (ga *GPUAgentGPUClient) ResetMetrics() error {
	// reset all label based fields
	for _, prommetric := range ga.fieldMetricsMap {
		prommetric.Metric.Reset()
	}
	return nil
}

func (ga *GPUAgentGPUClient) GetExporterNonGPULabels() []string {
	labelList := []string{
		strings.ToLower(exportermetrics.MetricLabel_HOSTNAME.String()),
	}
	// Add custom labels
	for label := range ga.customLabelMap {
		labelList = append(labelList, strings.ToLower(label))
	}
	return labelList
}

func (ga *GPUAgentGPUClient) GetExportLabels() []string {
	labelList := []string{}
	for key, enabled := range ga.exportLabels {
		if !enabled {
			continue
		}
		labelList = append(labelList, strings.ToLower(key))
	}

	for key := range ga.extraPodLabelsMap {
		exists := false
		for _, label := range labelList {
			if key == label {
				exists = true
				break
			}
		}
		if !exists {
			labelList = append(labelList, key)
		}
	}

	for key := range ga.customLabelMap {
		exists := false
		for _, label := range labelList {
			if key == label {
				exists = true
				break
			}
		}

		// Add only unique labels to export labels
		if !exists {
			labelList = append(labelList, key)
		}
	}

	return labelList
}

func (ga *GPUAgentGPUClient) initLabelConfigs(config *exportermetrics.GPUMetricConfig) {
	// exportLabels is read under labelMapMu.RLock by populateLabelsFromGPU, which the
	// high-res workload-label cache ticker drives concurrently with this reload-time
	// rebuild; guard the write so the two cannot race.
	ga.labelMapMu.Lock()
	defer ga.labelMapMu.Unlock()
	ga.labelInputGen.Add(1)

	// list of mandatory labels
	ga.exportLabels = make(map[string]bool)

	// common labels
	for _, name := range exportermetrics.MetricLabel_name {
		ga.exportLabels[name] = false
	}
	for _, name := range exportermetrics.GPUMetricLabel_name {
		ga.exportLabels[name] = false
	}
	// only mandatory labels are set for default
	for _, name := range gpuMandatoryLables {
		ga.exportLabels[name] = true
	}

	if config != nil {
		for _, name := range config.GetLabels() {
			name = strings.ToUpper(name)
			if _, ok := ga.exportLabels[name]; ok {
				logger.Log.Printf("label %v enabled", name)
				ga.exportLabels[name] = true
			}
		}
	}

	if ga.exportLabels[exportermetrics.MetricLabel_POD_UUID.String()] {
		ga.podInfoEnabled = true
	}
	logger.Log.Printf("export-labels updated to %v", ga.exportLabels)
}

func (ga *GPUAgentGPUClient) initAfidMetrics(config *exportermetrics.GPUMetricConfig) {
	afidField := exportermetrics.GPUMetricField_GPU_AFID_ERRORS.String()
	ga.enableAfidMetrics = true
	if !ga.getExporterFieldState(afidField) {
		ga.enableAfidMetrics = false
	}
	if !utils.IsCperEnabled() {
		ga.enableAfidMetrics = false
	}
	logger.Log.Printf("AFID metric state set to %v", ga.enableAfidMetrics)
}

func (ga *GPUAgentGPUClient) initProfilerMetrics(config *exportermetrics.GPUMetricConfig) {
	curNodeName, _ := utils.GetHostName()
	// perf metrics are disabled by default as it has a cost associated
	ga.enableProfileMetrics = false
	// check for disable state else enable profiler metrics
	if config != nil && config.GetProfilerMetrics() != nil {
		profilerConfigMap := config.GetProfilerMetrics()
		// check for hostname entry - higher presedence
		if enabled, ok := profilerConfigMap[curNodeName]; ok {
			ga.enableProfileMetrics = enabled
		} else if enabled, ok := profilerConfigMap["all"]; ok {
			ga.enableProfileMetrics = enabled
		}
	}
	logger.Log.Printf("profiler metric state set for %v -> %v", curNodeName, ga.enableProfileMetrics)

	events.EmitInfo(ga.GetContext(), events.ProfilerStateChanged,
		fmt.Sprintf("profiler metrics %s on %s (ProfilerMetrics config)",
			profilerStateLabel(ga.enableProfileMetrics), curNodeName))
}

func profilerStateLabel(enabled bool) string {
	if enabled {
		return "enabled"
	}
	return "disabled"
}

func (ga *GPUAgentGPUClient) initCustomLabels(config *exportermetrics.GPUMetricConfig) {
	ga.labelMapMu.Lock()
	defer ga.labelMapMu.Unlock()
	ga.labelInputGen.Add(1)
	ga.customLabelMap = make(map[string]string)
	disallowedLabels := []string{}
	if config != nil && config.GetCustomLabels() != nil {
		for _, name := range exportermetrics.GPUMetricLabel_name {
			found := false
			for _, cname := range ga.allowedCustomLabels {
				if name == cname {
					found = true
					break
				}
			}
			if !found {
				disallowedLabels = append(disallowedLabels, strings.ToLower(name))
			}
		}
		cl := config.GetCustomLabels()
		labelCount := 0

		for l, value := range cl {
			if labelCount >= globals.MaxSupportedCustomLabels {
				logger.Log.Printf("Max custom labels supported: %v, ignoring extra labels.", globals.MaxSupportedCustomLabels)
				break
			}
			label := strings.ToLower(l)

			// Check if custom label is a mandatory label, ignore if true
			found := false
			for _, dlabel := range disallowedLabels {
				if dlabel == label {
					logger.Log.Printf("Label %s cannot be customized, ignoring...", dlabel)
					found = true
					break
				}
			}
			if found {
				continue
			}

			// Store all custom labels
			ga.customLabelMap[label] = value
			labelCount++
		}
	}
	logger.Log.Printf("custom labels being exported: %v", ga.customLabelMap)
}

func (ga *GPUAgentGPUClient) initGPUSelectorConfig(config *exportermetrics.GPUMetricConfig) {
	if config != nil && config.GetSelector() != "" {
		selector := config.GetSelector()
		indices, err := parserutil.RangeStrToIntIndices(selector)
		if err != nil {
			logger.Log.Printf("GPUConfig.Selector parsing err :%v", err)
			logger.Log.Printf("monitoring all gpu instances")
			return
		}
		for _, ins := range indices {
			ga.gpuSelectorMap[ins] = true
		}
	}
}

// getExporterFieldState returns true if field is enabled for export
// should be called after initFieldConfig
func (ga *GPUAgentGPUClient) getExporterFieldState(field string) bool {
	ga.exportFieldMapMu.RLock()
	enabled, ok := ga.exportFieldMap[strings.ToUpper(field)]
	ga.exportFieldMapMu.RUnlock()
	if !ok {
		return false
	}
	return enabled
}

// High-resolution mode uses this same config-driven enable path: the pull path
// runs every scrape there too, so both views carry one field list. Profiler
// fields remain gated separately by initProfilerMetrics.
func (ga *GPUAgentGPUClient) initFieldConfig(config *exportermetrics.GPUMetricConfig) {
	ga.exportFieldMapMu.Lock()
	defer ga.exportFieldMapMu.Unlock()
	defer ga.exportFieldGen.Add(1)
	ga.exportFieldMap = make(map[string]bool)
	// setup metric fields in map to be monitored
	// init the map with all supported strings from enum
	enable_default := true
	if config != nil && len(config.GetFields()) != 0 {
		enable_default = false
	}
	for _, name := range exportermetrics.GPUMetricField_name {
		ga.exportFieldMap[name] = enable_default
	}
	if config == nil || len(config.GetFields()) == 0 {
		return
	}
	for _, fieldName := range config.GetFields() {
		fieldName = strings.ToUpper(fieldName)
		if _, ok := ga.exportFieldMap[fieldName]; ok {
			ga.exportFieldMap[fieldName] = true
		}
	}
	// print disabled short list
	for k, v := range ga.exportFieldMap {
		if !v {
			logger.Log.Printf("%v field is disabled", k)
		} else {
			logger.Debugf("%v field is enabled", k)
		}
	}
}

// extra counters for exporter-derived fields
var profilerDerivedDeps = map[string][]string{
	exportermetrics.GPUMetricField_GPU_PROF_OCCUPANCY_ELAPSED.String(): {"GRBM_GUI_ACTIVE"},
}

// sorted+deduped: stream reconfigure compares with slices.Equal; aliases are shared
func (ga *GPUAgentGPUClient) getProfilerFields(sampleAll bool) []string {
	ga.exportFieldMapMu.RLock()
	defer ga.exportFieldMapMu.RUnlock()
	profilerFields := []string{}
	for f, meta := range ga.fieldMetricsMap {
		if meta.Alias == "" || (!sampleAll && !ga.exportFieldMap[f]) {
			continue
		}
		profilerFields = append(profilerFields, meta.Alias)
		profilerFields = append(profilerFields, profilerDerivedDeps[f]...)
	}
	slices.Sort(profilerFields)
	return slices.Compact(profilerFields)
}

func (ga *GPUAgentGPUClient) initFieldMetricsMap() {
	// Guard the whole-map replace with exportFieldMapMu so the background slow
	// writer's gatherGPUFamilies (which reads fieldMetricsMap under the same lock)
	// cannot observe a torn/replaced map during a config reload.
	ga.exportFieldMapMu.Lock()
	defer ga.exportFieldMapMu.Unlock()
	//nolint
	ga.fieldMetricsMap = map[string]FieldMeta{
		exportermetrics.GPUMetricField_GPU_NODES_TOTAL.String():                                              FieldMeta{Metric: ga.metrics.gpuNodesTotal},
		exportermetrics.GPUMetricField_GPU_PACKAGE_POWER.String():                                            FieldMeta{Metric: ga.metrics.gpuPackagePower},
		exportermetrics.GPUMetricField_GPU_AVERAGE_PACKAGE_POWER.String():                                    FieldMeta{Metric: ga.metrics.gpuAvgPkgPower},
		exportermetrics.GPUMetricField_GPU_UBB_POWER.String():                                                FieldMeta{Metric: ga.metrics.gpuUbbPower},
		exportermetrics.GPUMetricField_GPU_EDGE_TEMPERATURE.String():                                         FieldMeta{Metric: ga.metrics.gpuEdgeTemp},
		exportermetrics.GPUMetricField_GPU_JUNCTION_TEMPERATURE.String():                                     FieldMeta{Metric: ga.metrics.gpuJunctionTemp},
		exportermetrics.GPUMetricField_GPU_MEMORY_TEMPERATURE.String():                                       FieldMeta{Metric: ga.metrics.gpuMemoryTemp},
		exportermetrics.GPUMetricField_GPU_HBM_TEMPERATURE.String():                                          FieldMeta{Metric: ga.metrics.gpuHBMTemp},
		exportermetrics.GPUMetricField_GPU_GFX_ACTIVITY.String():                                             FieldMeta{Metric: ga.metrics.gpuGFXActivity},
		exportermetrics.GPUMetricField_GPU_UMC_ACTIVITY.String():                                             FieldMeta{Metric: ga.metrics.gpuUMCActivity},
		exportermetrics.GPUMetricField_GPU_MMA_ACTIVITY.String():                                             FieldMeta{Metric: ga.metrics.gpuMMAActivity},
		exportermetrics.GPUMetricField_GPU_VCN_ACTIVITY.String():                                             FieldMeta{Metric: ga.metrics.gpuVCNActivity},
		exportermetrics.GPUMetricField_GPU_JPEG_ACTIVITY.String():                                            FieldMeta{Metric: ga.metrics.gpuJPEGActivity},
		exportermetrics.GPUMetricField_GPU_VOLTAGE.String():                                                  FieldMeta{Metric: ga.metrics.gpuVoltage},
		exportermetrics.GPUMetricField_GPU_GFX_VOLTAGE.String():                                              FieldMeta{Metric: ga.metrics.gpuGFXVoltage},
		exportermetrics.GPUMetricField_GPU_MEMORY_VOLTAGE.String():                                           FieldMeta{Metric: ga.metrics.gpuMemVoltage},
		exportermetrics.GPUMetricField_PCIE_SPEED.String():                                                   FieldMeta{Metric: ga.metrics.gpuPCIeSpeed},
		exportermetrics.GPUMetricField_PCIE_MAX_SPEED.String():                                               FieldMeta{Metric: ga.metrics.gpuPCIeMaxSpeed},
		exportermetrics.GPUMetricField_PCIE_BANDWIDTH.String():                                               FieldMeta{Metric: ga.metrics.gpuPCIeBandwidth},
		exportermetrics.GPUMetricField_GPU_ENERGY_CONSUMED.String():                                          FieldMeta{Metric: ga.metrics.gpuEnergyConsumed},
		exportermetrics.GPUMetricField_PCIE_REPLAY_COUNT.String():                                            FieldMeta{Metric: ga.metrics.gpuPCIeReplayCount},
		exportermetrics.GPUMetricField_PCIE_RECOVERY_COUNT.String():                                          FieldMeta{Metric: ga.metrics.gpuPCIeRecoveryCount},
		exportermetrics.GPUMetricField_PCIE_REPLAY_ROLLOVER_COUNT.String():                                   FieldMeta{Metric: ga.metrics.gpuPCIeReplayRolloverCount},
		exportermetrics.GPUMetricField_PCIE_NACK_SENT_COUNT.String():                                         FieldMeta{Metric: ga.metrics.gpuPCIeNACKSentCount},
		exportermetrics.GPUMetricField_PCIE_NACK_RECEIVED_COUNT.String():                                     FieldMeta{Metric: ga.metrics.gpuPCIeNACKReceivedCount},
		exportermetrics.GPUMetricField_GPU_CLOCK.String():                                                    FieldMeta{Metric: ga.metrics.gpuClock},
		exportermetrics.GPUMetricField_GPU_MIN_CLOCK.String():                                                FieldMeta{Metric: ga.metrics.gpuMinClock},
		exportermetrics.GPUMetricField_GPU_MAX_CLOCK.String():                                                FieldMeta{Metric: ga.metrics.gpuMaxClock},
		exportermetrics.GPUMetricField_GPU_POWER_USAGE.String():                                              FieldMeta{Metric: ga.metrics.gpuPowerUsage},
		exportermetrics.GPUMetricField_GPU_VRAM_MAX_BANDWIDTH.String():                                       FieldMeta{Metric: ga.metrics.gpuVramMaxBandwidth},
		exportermetrics.GPUMetricField_GPU_TOTAL_VRAM.String():                                               FieldMeta{Metric: ga.metrics.gpuTotalVram},
		exportermetrics.GPUMetricField_GPU_ECC_CORRECT_TOTAL.String():                                        FieldMeta{Metric: ga.metrics.gpuEccCorrectTotal},
		exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_TOTAL.String():                                      FieldMeta{Metric: ga.metrics.gpuEccUncorrectTotal},
		exportermetrics.GPUMetricField_GPU_ECC_CORRECT_SDMA.String():                                         FieldMeta{Metric: ga.metrics.gpuEccCorrectSDMA},
		exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_SDMA.String():                                       FieldMeta{Metric: ga.metrics.gpuEccUncorrectSDMA},
		exportermetrics.GPUMetricField_GPU_ECC_CORRECT_GFX.String():                                          FieldMeta{Metric: ga.metrics.gpuEccCorrectGFX},
		exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_GFX.String():                                        FieldMeta{Metric: ga.metrics.gpuEccUncorrectGFX},
		exportermetrics.GPUMetricField_GPU_ECC_CORRECT_MMHUB.String():                                        FieldMeta{Metric: ga.metrics.gpuEccCorrectMMHUB},
		exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_MMHUB.String():                                      FieldMeta{Metric: ga.metrics.gpuEccUncorrectMMHUB},
		exportermetrics.GPUMetricField_GPU_ECC_CORRECT_ATHUB.String():                                        FieldMeta{Metric: ga.metrics.gpuEccCorrectATHUB},
		exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_ATHUB.String():                                      FieldMeta{Metric: ga.metrics.gpuEccUncorrectATHUB},
		exportermetrics.GPUMetricField_GPU_ECC_CORRECT_BIF.String():                                          FieldMeta{Metric: ga.metrics.gpuEccCorrectBIF},
		exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_BIF.String():                                        FieldMeta{Metric: ga.metrics.gpuEccUncorrectBIF},
		exportermetrics.GPUMetricField_GPU_ECC_CORRECT_HDP.String():                                          FieldMeta{Metric: ga.metrics.gpuEccCorrectHDP},
		exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_HDP.String():                                        FieldMeta{Metric: ga.metrics.gpuEccUncorrectHDP},
		exportermetrics.GPUMetricField_GPU_ECC_CORRECT_XGMI_WAFL.String():                                    FieldMeta{Metric: ga.metrics.gpuEccCorrectXgmiWAFL},
		exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_XGMI_WAFL.String():                                  FieldMeta{Metric: ga.metrics.gpuEccUncorrectXgmiWAFL},
		exportermetrics.GPUMetricField_GPU_ECC_CORRECT_DF.String():                                           FieldMeta{Metric: ga.metrics.gpuEccCorrectDF},
		exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_DF.String():                                         FieldMeta{Metric: ga.metrics.gpuEccUncorrectDF},
		exportermetrics.GPUMetricField_GPU_ECC_CORRECT_SMN.String():                                          FieldMeta{Metric: ga.metrics.gpuEccCorrectSMN},
		exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_SMN.String():                                        FieldMeta{Metric: ga.metrics.gpuEccUncorrectSMN},
		exportermetrics.GPUMetricField_GPU_ECC_CORRECT_SEM.String():                                          FieldMeta{Metric: ga.metrics.gpuEccCorrectSEM},
		exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_SEM.String():                                        FieldMeta{Metric: ga.metrics.gpuEccUncorrectSEM},
		exportermetrics.GPUMetricField_GPU_ECC_CORRECT_MP0.String():                                          FieldMeta{Metric: ga.metrics.gpuEccCorrectMP0},
		exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_MP0.String():                                        FieldMeta{Metric: ga.metrics.gpuEccUncorrectMP0},
		exportermetrics.GPUMetricField_GPU_ECC_CORRECT_MP1.String():                                          FieldMeta{Metric: ga.metrics.gpuEccCorrectMP1},
		exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_MP1.String():                                        FieldMeta{Metric: ga.metrics.gpuEccUncorrectMP1},
		exportermetrics.GPUMetricField_GPU_ECC_CORRECT_FUSE.String():                                         FieldMeta{Metric: ga.metrics.gpuEccCorrectFUSE},
		exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_FUSE.String():                                       FieldMeta{Metric: ga.metrics.gpuEccUncorrectFUSE},
		exportermetrics.GPUMetricField_GPU_ECC_CORRECT_UMC.String():                                          FieldMeta{Metric: ga.metrics.gpuEccCorrectUMC},
		exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_UMC.String():                                        FieldMeta{Metric: ga.metrics.gpuEccUncorrectUMC},
		exportermetrics.GPUMetricField_GPU_XGMI_NBR_0_NOP_TX.String():                                        FieldMeta{Metric: ga.metrics.xgmiNbrNopTx0},
		exportermetrics.GPUMetricField_GPU_XGMI_NBR_0_REQ_TX.String():                                        FieldMeta{Metric: ga.metrics.xgmiNbrReqTx0},
		exportermetrics.GPUMetricField_GPU_XGMI_NBR_0_RESP_TX.String():                                       FieldMeta{Metric: ga.metrics.xgmiNbrRespTx0},
		exportermetrics.GPUMetricField_GPU_XGMI_NBR_0_BEATS_TX.String():                                      FieldMeta{Metric: ga.metrics.xgmiNbrBeatsTx0},
		exportermetrics.GPUMetricField_GPU_XGMI_NBR_1_NOP_TX.String():                                        FieldMeta{Metric: ga.metrics.xgmiNbrNopTx1},
		exportermetrics.GPUMetricField_GPU_XGMI_NBR_1_REQ_TX.String():                                        FieldMeta{Metric: ga.metrics.xgmiNbrReqTx1},
		exportermetrics.GPUMetricField_GPU_XGMI_NBR_1_RESP_TX.String():                                       FieldMeta{Metric: ga.metrics.xgmiNbrRespTx1},
		exportermetrics.GPUMetricField_GPU_XGMI_NBR_1_BEATS_TX.String():                                      FieldMeta{Metric: ga.metrics.xgmiNbrBeatsTx1},
		exportermetrics.GPUMetricField_GPU_XGMI_NBR_0_TX_THRPUT.String():                                     FieldMeta{Metric: ga.metrics.xgmiNbrTxTput0},
		exportermetrics.GPUMetricField_GPU_XGMI_NBR_1_TX_THRPUT.String():                                     FieldMeta{Metric: ga.metrics.xgmiNbrTxTput1},
		exportermetrics.GPUMetricField_GPU_XGMI_NBR_2_TX_THRPUT.String():                                     FieldMeta{Metric: ga.metrics.xgmiNbrTxTput2},
		exportermetrics.GPUMetricField_GPU_XGMI_NBR_3_TX_THRPUT.String():                                     FieldMeta{Metric: ga.metrics.xgmiNbrTxTput3},
		exportermetrics.GPUMetricField_GPU_XGMI_NBR_4_TX_THRPUT.String():                                     FieldMeta{Metric: ga.metrics.xgmiNbrTxTput4},
		exportermetrics.GPUMetricField_GPU_XGMI_NBR_5_TX_THRPUT.String():                                     FieldMeta{Metric: ga.metrics.xgmiNbrTxTput5},
		exportermetrics.GPUMetricField_GPU_USED_VRAM.String():                                                FieldMeta{Metric: ga.metrics.gpuUsedVram},
		exportermetrics.GPUMetricField_GPU_FREE_VRAM.String():                                                FieldMeta{Metric: ga.metrics.gpuFreeVram},
		exportermetrics.GPUMetricField_GPU_TOTAL_VISIBLE_VRAM.String():                                       FieldMeta{Metric: ga.metrics.gpuTotalVisibleVram},
		exportermetrics.GPUMetricField_GPU_USED_VISIBLE_VRAM.String():                                        FieldMeta{Metric: ga.metrics.gpuUsedVisibleVram},
		exportermetrics.GPUMetricField_GPU_FREE_VISIBLE_VRAM.String():                                        FieldMeta{Metric: ga.metrics.gpuFreeVisibleVram},
		exportermetrics.GPUMetricField_GPU_TOTAL_GTT.String():                                                FieldMeta{Metric: ga.metrics.gpuTotalGTT},
		exportermetrics.GPUMetricField_GPU_USED_GTT.String():                                                 FieldMeta{Metric: ga.metrics.gpuUsedGTT},
		exportermetrics.GPUMetricField_GPU_FREE_GTT.String():                                                 FieldMeta{Metric: ga.metrics.gpuFreeGTT},
		exportermetrics.GPUMetricField_GPU_ECC_CORRECT_MCA.String():                                          FieldMeta{Metric: ga.metrics.gpuEccCorrectMCA},
		exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_MCA.String():                                        FieldMeta{Metric: ga.metrics.gpuEccUncorrectMCA},
		exportermetrics.GPUMetricField_GPU_ECC_CORRECT_VCN.String():                                          FieldMeta{Metric: ga.metrics.gpuEccCorrectVCN},
		exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_VCN.String():                                        FieldMeta{Metric: ga.metrics.gpuEccUncorrectVCN},
		exportermetrics.GPUMetricField_GPU_ECC_CORRECT_JPEG.String():                                         FieldMeta{Metric: ga.metrics.gpuEccCorrectJPEG},
		exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_JPEG.String():                                       FieldMeta{Metric: ga.metrics.gpuEccUncorrectJPEG},
		exportermetrics.GPUMetricField_GPU_ECC_CORRECT_IH.String():                                           FieldMeta{Metric: ga.metrics.gpuEccCorrectIH},
		exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_IH.String():                                         FieldMeta{Metric: ga.metrics.gpuEccUncorrectIH},
		exportermetrics.GPUMetricField_GPU_ECC_CORRECT_MPIO.String():                                         FieldMeta{Metric: ga.metrics.gpuEccCorrectMPIO},
		exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_MPIO.String():                                       FieldMeta{Metric: ga.metrics.gpuEccUncorrectMPIO},
		exportermetrics.GPUMetricField_GPU_HEALTH.String():                                                   FieldMeta{Metric: ga.metrics.gpuHealth},
		exportermetrics.GPUMetricField_GPU_XGMI_LINK_RX.String():                                             FieldMeta{Metric: ga.metrics.gpuXgmiLinkStatsRx},
		exportermetrics.GPUMetricField_GPU_XGMI_LINK_TX.String():                                             FieldMeta{Metric: ga.metrics.gpuXgmiLinkStatsTx},
		exportermetrics.GPUMetricField_GPU_VIOLATION_CURRENT_ACCUMULATED_COUNTER.String():                    FieldMeta{Metric: ga.metrics.gpuCurrAccCtr},
		exportermetrics.GPUMetricField_GPU_VIOLATION_PROCESSOR_HOT_RESIDENCY_ACCUMULATED.String():            FieldMeta{Metric: ga.metrics.gpuProcHRA},
		exportermetrics.GPUMetricField_GPU_VIOLATION_PPT_RESIDENCY_ACCUMULATED.String():                      FieldMeta{Metric: ga.metrics.gpuPPTRA},
		exportermetrics.GPUMetricField_GPU_VIOLATION_SOCKET_THERMAL_RESIDENCY_ACCUMULATED.String():           FieldMeta{Metric: ga.metrics.gpuSTRA},
		exportermetrics.GPUMetricField_GPU_VIOLATION_VR_THERMAL_RESIDENCY_ACCUMULATED.String():               FieldMeta{Metric: ga.metrics.gpuVRTRA},
		exportermetrics.GPUMetricField_GPU_VIOLATION_HBM_THERMAL_RESIDENCY_ACCUMULATED.String():              FieldMeta{Metric: ga.metrics.gpuHBMTRA},
		exportermetrics.GPUMetricField_GPU_VIOLATION_PROCESSOR_HOT_RESIDENCY_PERCENTAGE.String():             FieldMeta{Metric: ga.metrics.gpuProcHRPercent},
		exportermetrics.GPUMetricField_GPU_VIOLATION_PPT_RESIDENCY_PERCENTAGE.String():                       FieldMeta{Metric: ga.metrics.gpuPPTRPercent},
		exportermetrics.GPUMetricField_GPU_VIOLATION_SOCKET_THERMAL_RESIDENCY_PERCENTAGE.String():            FieldMeta{Metric: ga.metrics.gpuSTRPercent},
		exportermetrics.GPUMetricField_GPU_VIOLATION_VR_THERMAL_RESIDENCY_PERCENTAGE.String():                FieldMeta{Metric: ga.metrics.gpuVRTRPercent},
		exportermetrics.GPUMetricField_GPU_VIOLATION_HBM_THERMAL_RESIDENCY_PERCENTAGE.String():               FieldMeta{Metric: ga.metrics.gpuHBMTRPercent},
		exportermetrics.GPUMetricField_GPU_VIOLATION_GFX_CLOCK_BELOW_HOST_LIMIT_POWER_ACCUMULATED.String():   FieldMeta{Metric: ga.metrics.gpuGfxBelowHostLimitPowerAcc},
		exportermetrics.GPUMetricField_GPU_VIOLATION_GFX_CLOCK_BELOW_HOST_LIMIT_THERMAL_ACCUMULATED.String(): FieldMeta{Metric: ga.metrics.gpuGfxBelowHostLimitTHMAcc},
		exportermetrics.GPUMetricField_GPU_VIOLATION_LOW_UTILIZATION_ACCUMULATED.String():                    FieldMeta{Metric: ga.metrics.gpuGfxLowUtilizationAcc},
		exportermetrics.GPUMetricField_GPU_VIOLATION_GFX_CLOCK_BELOW_HOST_LIMIT_TOTAL_ACCUMULATED.String():   FieldMeta{Metric: ga.metrics.gpuGfxBelowHostLimitTotalAcc},
		exportermetrics.GPUMetricField_GPU_VIOLATION_GFX_CLOCK_BELOW_HOST_LIMIT_POWER_PERCENTAGE.String():    FieldMeta{Metric: ga.metrics.gpuGfxBelowHostLimitPowerPercent},
		exportermetrics.GPUMetricField_GPU_VIOLATION_GFX_CLOCK_BELOW_HOST_LIMIT_THERMAL_PERCENTAGE.String():  FieldMeta{Metric: ga.metrics.gpuGfxBelowHostLimitTHMPercent},
		exportermetrics.GPUMetricField_GPU_VIOLATION_LOW_UTILIZATION_PERCENTAGE.String():                     FieldMeta{Metric: ga.metrics.gpuGfxLowUtilizationPercent},
		exportermetrics.GPUMetricField_GPU_VIOLATION_GFX_CLOCK_BELOW_HOST_LIMIT_TOTAL_PERCENTAGE.String():    FieldMeta{Metric: ga.metrics.gpuGfxBelowHostLimitTotalPercent},
		// instantaneous busy metrics
		exportermetrics.GPUMetricField_GPU_GFX_BUSY_INSTANTANEOUS.String():   FieldMeta{Metric: ga.metrics.gpuGfxBusyInst},
		exportermetrics.GPUMetricField_GPU_VCN_BUSY_INSTANTANEOUS.String():   FieldMeta{Metric: ga.metrics.gpuVcnBusyInst},
		exportermetrics.GPUMetricField_GPU_JPEG_BUSY_INSTANTANEOUS.String():  FieldMeta{Metric: ga.metrics.gpuJpegBusyInst},
		exportermetrics.GPUMetricField_PCIE_RX.String():                      FieldMeta{Metric: ga.metrics.gpuPcieRx},
		exportermetrics.GPUMetricField_PCIE_TX.String():                      FieldMeta{Metric: ga.metrics.gpuPcieTx},
		exportermetrics.GPUMetricField_PCIE_BIDIRECTIONAL_BANDWIDTH.String(): FieldMeta{Metric: ga.metrics.gpuPcieBidirBandwidth},
		exportermetrics.GPUMetricField_GPU_AFID_ERRORS.String():              FieldMeta{Metric: ga.metrics.gpuAfidErrors},
		// ECC deferred errors
		exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_TOTAL.String():     FieldMeta{Metric: ga.metrics.gpuEccDeferredTotal},
		exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_SDMA.String():      FieldMeta{Metric: ga.metrics.gpuEccDeferredSDMA},
		exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_GFX.String():       FieldMeta{Metric: ga.metrics.gpuEccDeferredGFX},
		exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_MMHUB.String():     FieldMeta{Metric: ga.metrics.gpuEccDeferredMMHUB},
		exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_ATHUB.String():     FieldMeta{Metric: ga.metrics.gpuEccDeferredATHUB},
		exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_BIF.String():       FieldMeta{Metric: ga.metrics.gpuEccDeferredBIF},
		exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_HDP.String():       FieldMeta{Metric: ga.metrics.gpuEccDeferredHDP},
		exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_XGMI_WAFL.String(): FieldMeta{Metric: ga.metrics.gpuEccDeferredXgmiWAFL},
		exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_DF.String():        FieldMeta{Metric: ga.metrics.gpuEccDeferredDF},
		exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_SMN.String():       FieldMeta{Metric: ga.metrics.gpuEccDeferredSMN},
		exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_SEM.String():       FieldMeta{Metric: ga.metrics.gpuEccDeferredSEM},
		exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_MP0.String():       FieldMeta{Metric: ga.metrics.gpuEccDeferredMP0},
		exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_MP1.String():       FieldMeta{Metric: ga.metrics.gpuEccDeferredMP1},
		exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_FUSE.String():      FieldMeta{Metric: ga.metrics.gpuEccDeferredFUSE},
		exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_UMC.String():       FieldMeta{Metric: ga.metrics.gpuEccDeferredUMC},
		exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_MCA.String():       FieldMeta{Metric: ga.metrics.gpuEccDeferredMCA},
		exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_VCN.String():       FieldMeta{Metric: ga.metrics.gpuEccDeferredVCN},
		exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_JPEG.String():      FieldMeta{Metric: ga.metrics.gpuEccDeferredJPEG},
		exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_IH.String():        FieldMeta{Metric: ga.metrics.gpuEccDeferredIH},
		exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_MPIO.String():      FieldMeta{Metric: ga.metrics.gpuEccDeferredMPIO},

		// profiler entries
		exportermetrics.GPUMetricField_GPU_PROF_GRBM_GUI_ACTIVE.String():                    FieldMeta{Metric: ga.metrics.gpuGrbmGuiActivity, Alias: "GRBM_GUI_ACTIVE"},
		exportermetrics.GPUMetricField_GPU_PROF_SQ_WAVES.String():                           FieldMeta{Metric: ga.metrics.gpuSqWaves, Alias: "SQ_WAVES"},
		exportermetrics.GPUMetricField_GPU_PROF_GRBM_COUNT.String():                         FieldMeta{Metric: ga.metrics.gpuGrbmCount, Alias: "GRBM_COUNT"},
		exportermetrics.GPUMetricField_GPU_PROF_FETCH_SIZE.String():                         FieldMeta{Metric: ga.metrics.gpuFetchSize, Alias: "FETCH_SIZE"},
		exportermetrics.GPUMetricField_GPU_PROF_WRITE_SIZE.String():                         FieldMeta{Metric: ga.metrics.gpuWriteSize, Alias: "WRITE_SIZE"},
		exportermetrics.GPUMetricField_GPU_PROF_TOTAL_16_OPS.String():                       FieldMeta{Metric: ga.metrics.gpuTotal16Ops, Alias: "TOTAL_16_OPS"},
		exportermetrics.GPUMetricField_GPU_PROF_TOTAL_32_OPS.String():                       FieldMeta{Metric: ga.metrics.gpuTotal32Ops, Alias: "TOTAL_32_OPS"},
		exportermetrics.GPUMetricField_GPU_PROF_TOTAL_64_OPS.String():                       FieldMeta{Metric: ga.metrics.gpuTotal64Ops, Alias: "TOTAL_64_OPS"},
		exportermetrics.GPUMetricField_GPU_PROF_CPC_CPC_STAT_BUSY.String():                  FieldMeta{Metric: ga.metrics.gpuCpcStatBusy, Alias: "CPC_CPC_STAT_BUSY"},
		exportermetrics.GPUMetricField_GPU_PROF_CPC_CPC_STAT_IDLE.String():                  FieldMeta{Metric: ga.metrics.gpuCpcStatIdle, Alias: "CPC_CPC_STAT_IDLE"},
		exportermetrics.GPUMetricField_GPU_PROF_CPC_CPC_STAT_STALL.String():                 FieldMeta{Metric: ga.metrics.gpuCpcStatStall, Alias: "CPC_CPC_STAT_STALL"},
		exportermetrics.GPUMetricField_GPU_PROF_CPC_CPC_TCIU_BUSY.String():                  FieldMeta{Metric: ga.metrics.gpuCpcTciuBusy, Alias: "CPC_CPC_TCIU_BUSY"},
		exportermetrics.GPUMetricField_GPU_PROF_CPC_CPC_TCIU_IDLE.String():                  FieldMeta{Metric: ga.metrics.gpuCpcTciuIdle, Alias: "CPC_CPC_TCIU_IDLE"},
		exportermetrics.GPUMetricField_GPU_PROF_CPC_CPC_UTCL2IU_BUSY.String():               FieldMeta{Metric: ga.metrics.gpuCpcUtcl2iuBusy, Alias: "CPC_CPC_UTCL2IU_BUSY"},
		exportermetrics.GPUMetricField_GPU_PROF_CPC_CPC_UTCL2IU_IDLE.String():               FieldMeta{Metric: ga.metrics.gpuCpcUtcl2iuIdle, Alias: "CPC_CPC_UTCL2IU_IDLE"},
		exportermetrics.GPUMetricField_GPU_PROF_CPC_CPC_UTCL2IU_STALL.String():              FieldMeta{Metric: ga.metrics.gpuCpcUtcl2iuStall, Alias: "CPC_CPC_UTCL2IU_STALL"},
		exportermetrics.GPUMetricField_GPU_PROF_CPC_ME1_BUSY_FOR_PACKET_DECODE.String():     FieldMeta{Metric: ga.metrics.gpuCpcME1BusyForPacketDecode, Alias: "CPC_ME1_BUSY_FOR_PACKET_DECODE"},
		exportermetrics.GPUMetricField_GPU_PROF_CPC_ME1_DC0_SPI_BUSY.String():               FieldMeta{Metric: ga.metrics.gpuCpcME1Dc0SpiBusy, Alias: "CPC_ME1_DC0_SPI_BUSY"},
		exportermetrics.GPUMetricField_GPU_PROF_CPC_UTCL1_STALL_ON_TRANSLATION.String():     FieldMeta{Metric: ga.metrics.gpuCpcUtcl1StallOnTranslation, Alias: "CPC_UTCL1_STALL_ON_TRANSLATION"},
		exportermetrics.GPUMetricField_GPU_PROF_CPC_ALWAYS_COUNT.String():                   FieldMeta{Metric: ga.metrics.gpuCpcAlwaysCount, Alias: "CPC_ALWAYS_COUNT"},
		exportermetrics.GPUMetricField_GPU_PROF_CPC_ADC_VALID_CHUNK_NOT_AVAIL.String():      FieldMeta{Metric: ga.metrics.gpuCpcAdcValidChunkNotAvail, Alias: "CPC_ADC_VALID_CHUNK_NOT_AVAIL"},
		exportermetrics.GPUMetricField_GPU_PROF_CPC_ADC_DISPATCH_ALLOC_DONE.String():        FieldMeta{Metric: ga.metrics.gpuCpcAdcDispatchAllocDone, Alias: "CPC_ADC_DISPATCH_ALLOC_DONE"},
		exportermetrics.GPUMetricField_GPU_PROF_CPC_ADC_VALID_CHUNK_END.String():            FieldMeta{Metric: ga.metrics.gpuCpcAdcValidChunkEnd, Alias: "CPC_ADC_VALID_CHUNK_END"},
		exportermetrics.GPUMetricField_GPU_PROF_CPC_SYNC_FIFO_FULL_LEVEL.String():           FieldMeta{Metric: ga.metrics.gpuCpcSynFifoFullLevel, Alias: "CPC_SYNC_FIFO_FULL_LEVEL"},
		exportermetrics.GPUMetricField_GPU_PROF_CPC_SYNC_FIFO_FULL.String():                 FieldMeta{Metric: ga.metrics.gpuCpcSynFifoFull, Alias: "CPC_SYNC_FIFO_FULL"},
		exportermetrics.GPUMetricField_GPU_PROF_CPC_GD_BUSY.String():                        FieldMeta{Metric: ga.metrics.gpuCpcGdBusy, Alias: "CPC_GD_BUSY"},
		exportermetrics.GPUMetricField_GPU_PROF_CPC_TG_SEND.String():                        FieldMeta{Metric: ga.metrics.gpuCpcTgSend, Alias: "CPC_TG_SEND"},
		exportermetrics.GPUMetricField_GPU_PROF_CPC_WALK_NEXT_CHUNK.String():                FieldMeta{Metric: ga.metrics.gpuCpcWalkNextChunk, Alias: "CPC_WALK_NEXT_CHUNK"},
		exportermetrics.GPUMetricField_GPU_PROF_CPC_STALLED_BY_SE0_SPI.String():             FieldMeta{Metric: ga.metrics.gpuCpcStalledBySe0Spi, Alias: "CPC_STALLED_BY_SE0_SPI"},
		exportermetrics.GPUMetricField_GPU_PROF_CPC_STALLED_BY_SE1_SPI.String():             FieldMeta{Metric: ga.metrics.gpuCpcStalledBySe1Spi, Alias: "CPC_STALLED_BY_SE1_SPI"},
		exportermetrics.GPUMetricField_GPU_PROF_CPC_STALLED_BY_SE2_SPI.String():             FieldMeta{Metric: ga.metrics.gpuCpcStalledBySe2Spi, Alias: "CPC_STALLED_BY_SE2_SPI"},
		exportermetrics.GPUMetricField_GPU_PROF_CPC_STALLED_BY_SE3_SPI.String():             FieldMeta{Metric: ga.metrics.gpuCpcStalledBySe3Spi, Alias: "CPC_STALLED_BY_SE3_SPI"},
		exportermetrics.GPUMetricField_GPU_PROF_CPC_LTE_ALL.String():                        FieldMeta{Metric: ga.metrics.gpuCpcLteAll, Alias: "CPC_LTE_ALL"},
		exportermetrics.GPUMetricField_GPU_PROF_CPC_SYNC_WRREQ_FIFO_BUSY.String():           FieldMeta{Metric: ga.metrics.gpuCpcSyncWrreqFifoBusy, Alias: "CPC_SYNC_WRREQ_FIFO_BUSY"},
		exportermetrics.GPUMetricField_GPU_PROF_CPC_CANE_BUSY.String():                      FieldMeta{Metric: ga.metrics.gpuCpcCaneBusy, Alias: "CPC_CANE_BUSY"},
		exportermetrics.GPUMetricField_GPU_PROF_CPC_CANE_STALL.String():                     FieldMeta{Metric: ga.metrics.gpuCpcCaneStall, Alias: "CPC_CANE_STALL"},
		exportermetrics.GPUMetricField_GPU_PROF_CPF_CMP_UTCL1_STALL_ON_TRANSLATION.String(): FieldMeta{Metric: ga.metrics.gpuCpfCmpUtcl1StallOnTrnsalation, Alias: "CPF_CMP_UTCL1_STALL_ON_TRANSLATION"},
		exportermetrics.GPUMetricField_GPU_PROF_CPF_CPF_STAT_BUSY.String():                  FieldMeta{Metric: ga.metrics.gpuCpfStatBusy, Alias: "CPF_CPF_STAT_BUSY"},
		exportermetrics.GPUMetricField_GPU_PROF_CPF_CPF_STAT_IDLE.String():                  FieldMeta{Metric: ga.metrics.gpuCpfStatIdle, Alias: "CPF_CPF_STAT_IDLE"},
		exportermetrics.GPUMetricField_GPU_PROF_CPF_CPF_STAT_STALL.String():                 FieldMeta{Metric: ga.metrics.gpuCpfStatStall, Alias: "CPF_CPF_STAT_STALL"},
		exportermetrics.GPUMetricField_GPU_PROF_CPF_CPF_TCIU_BUSY.String():                  FieldMeta{Metric: ga.metrics.gpuCpfStatTciuBusy, Alias: "CPF_CPF_TCIU_BUSY"},
		exportermetrics.GPUMetricField_GPU_PROF_CPF_CPF_TCIU_IDLE.String():                  FieldMeta{Metric: ga.metrics.gpuCpfStatTciuIdle, Alias: "CPF_CPF_TCIU_IDLE"},
		exportermetrics.GPUMetricField_GPU_PROF_CPF_CPF_TCIU_STALL.String():                 FieldMeta{Metric: ga.metrics.gpuCpfStatTciuStall, Alias: "CPF_CPF_TCIU_STALL"},
		exportermetrics.GPUMetricField_GPU_PROF_GUI_UTIL_PERCENT.String():                   FieldMeta{Metric: ga.metrics.gpuGPUUtil, Alias: "GPU_UTIL"},
		exportermetrics.GPUMetricField_GPU_PROF_OCCUPANCY_PERCENT.String():                  FieldMeta{Metric: ga.metrics.gpuOccPercent, Alias: "OccupancyPercent"},
		exportermetrics.GPUMetricField_GPU_PROF_TENSOR_ACTIVE_PERCENT.String():              FieldMeta{Metric: ga.metrics.gpuTensorActivePercent, Alias: "MfmaUtil"},
		exportermetrics.GPUMetricField_GPU_PROF_VALU_PIPE_ISSUE_UTIL.String():               FieldMeta{Metric: ga.metrics.gpuValuPipeIssueUtil, Alias: "ValuPipeIssueUtil"},
		exportermetrics.GPUMetricField_GPU_PROF_SM_ACTIVE.String():                          FieldMeta{Metric: ga.metrics.gpuSMActive, Alias: "VALUBusy"},
		exportermetrics.GPUMetricField_GPU_PROF_OCCUPANCY_ELAPSED.String():                  FieldMeta{Metric: ga.metrics.gpuOccElapsed, Alias: "MeanOccupancyPerActiveCU"},
		exportermetrics.GPUMetricField_GPU_PROF_OCCUPANCY_PER_ACTIVE_CU.String():            FieldMeta{Metric: ga.metrics.gpuOccPerActiveCU, Alias: "MeanOccupancyPerActiveCU"},
		exportermetrics.GPUMetricField_GPU_PROF_OCCUPANCY_PER_CU.String():                   FieldMeta{Metric: ga.metrics.gpuMeanOccPerCU, Alias: "MeanOccupancyPerCU"},
		exportermetrics.GPUMetricField_GPU_PROF_SIMD_UTILIZATION.String():                   FieldMeta{Metric: ga.metrics.gpuSimdActive, Alias: "SIMD_UTILIZATION"},
		exportermetrics.GPUMetricField_GPU_PROCESS_CU_OCCUPANCY.String():                    FieldMeta{Metric: ga.metrics.gpuProcessCuOcc},
	}
	logger.Log.Printf("Total GPU fields supported : %+v", len(ga.fieldMetricsMap))

}

func (ga *GPUAgentGPUClient) initProfilerMetricsField() {
	if ga.isProfilerEnabled() {
		// Get profiler config and set sampling interval
		profilerConfig := ga.gpuHandler.mh.GetProfilerConfig()
		if profilerConfig != nil {
			ga.rocpclient.SetSamplingInterval(profilerConfig.GetSamplingInterval())
			ga.rocpclient.SetPtlDelay(profilerConfig.GetPtlDelay())
		}

		sampleConfigured := profilerConfig.GetSampleConfigured()
		if sampleConfigured {
			logger.Log.Printf("ProfilerConfig.SampleConfigured set: sampling only configured profiler counters")
		}
		ga.rocpclient.SetFields(ga.getProfilerFields(!sampleConfigured))
		return
	}
	// to avoid exporting when disabled
	// update the exporter fields map to disable performance register fields
	ga.exportFieldMapMu.Lock()
	for i := profilerStarIndex; i <= profilerEndIndex; i++ {
		if name, exist := exportermetrics.GPUMetricField_name[i]; exist {
			fieldName := strings.ToUpper(name)
			if _, ok := ga.exportFieldMap[fieldName]; ok {
				ga.exportFieldMap[fieldName] = false
				logger.Log.Printf("%v field is disabled", fieldName)
			}
		}
	}
	ga.exportFieldMapMu.Unlock()
}

func (ga *GPUAgentGPUClient) initPrometheusMetrics() {
	nonGpuLabels := ga.GetExporterNonGPULabels()
	labels := ga.GetExportLabels()
	ga.metrics = &GpuMetrics{
		gpuNodesTotal: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_nodes_total",
			Help: "Number of GPUs in the node",
		},
			nonGpuLabels),
		gpuPackagePower: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_package_power",
			Help: "Current socket power in Watts",
		},
			labels),
		gpuAvgPkgPower: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_average_package_power",
			Help: "Average socket power in Watts",
		},
			labels),
		gpuUbbPower: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ubb_power",
			Help: "UBB (node) power in Watts; node-wide value, do not sum across GPUs",
		},
			labels),
		gpuEdgeTemp: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_edge_temperature",
			Help: "Current edge temperature in Celsius",
		},
			labels),
		gpuJunctionTemp: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_junction_temperature",
			Help: "Current junction/hotspot temperature in Celsius",
		},
			labels),
		gpuMemoryTemp: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_memory_temperature",
			Help: "Current memory temperature in Celsius",
		},
			labels),
		gpuHBMTemp: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_hbm_temperature",
			Help: "List of current HBM temperatures in Celsius",
		},
			append([]string{"hbm_index"}, labels...)),
		gpuGFXActivity: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_gfx_activity",
			Help: "Graphics engine usage in Percentage (0-100)",
		},
			labels),
		gpuUMCActivity: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_umc_activity",
			Help: "Memory engine usage in Percentage (0-100)",
		},
			labels),
		gpuMMAActivity: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_mma_activity",
			Help: "Average MultiMedia (MM) engine usage in Percentage (0-100)",
		},
			labels),
		gpuVCNActivity: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_vcn_activity",
			Help: "List of Video Core Next (VCN) encode/decode usage in percentage",
		},
			append([]string{"vcn_index"}, labels...)),
		gpuJPEGActivity: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_jpeg_activity",
			Help: "List of JPEG engine usage in Percentage (0-100)",
		},
			append([]string{"jpeg_index"}, labels...)),
		gpuVoltage: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_voltage",
			Help: "Current SoC voltage in mV",
		},
			labels),
		gpuGFXVoltage: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_gfx_voltage",
			Help: "Current gfx voltage in mV",
		},
			labels),
		gpuMemVoltage: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_memory_voltage",
			Help: "Current memory voltage in mV",
		},
			labels),
		gpuPCIeSpeed: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pcie_speed",
			Help: "Current PCIe speed in GT/s",
		},
			labels),
		gpuPCIeMaxSpeed: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pcie_max_speed",
			Help: "Maximum PCIe speed in GT/s",
		},
			labels),
		gpuPCIeBandwidth: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pcie_bandwidth",
			Help: "Current PCIe bandwidth in Mb/s",
		},
			labels),
		gpuEnergyConsumed: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_energy_consumed",
			Help: "Accumulated energy consumed by the GPU in uJ",
		},
			labels),
		gpuPCIeReplayCount: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pcie_replay_count",
			Help: "Total number of PCIe replays",
		},
			labels),
		gpuPCIeRecoveryCount: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pcie_recovery_count",
			Help: "Total number of PCIe recoveries",
		},
			labels),
		gpuPCIeReplayRolloverCount: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pcie_replay_rollover_count",
			Help: "PCIe replay accumulated count",
		},
			labels),
		gpuPCIeNACKSentCount: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pcie_nack_sent_count",
			Help: "PCIe NAK sent accumulated count",
		},
			labels),
		gpuPCIeNACKReceivedCount: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pcie_nack_received_count",
			Help: "PCIe NAK received accumulated count",
		},
			labels),
		gpuClock: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_clock",
			Help: "List of current GPU clock frequencies in MHz",
		},
			append([]string{"clock_index", "clock_type"}, labels...)),
		gpuMinClock: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_min_clock",
			Help: "List of current GPU min clock frequencies in MHz",
		},
			append([]string{"clock_index", "clock_type"}, labels...)),
		gpuMaxClock: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_max_clock",
			Help: "List of current GPU max clock frequencies in MHz",
		},
			append([]string{"clock_index", "clock_type"}, labels...)),
		gpuPowerUsage: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_power_usage",
			Help: "GPU Power usage in Watts",
		},
			labels),
		gpuVramMaxBandwidth: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_vram_max_bandwidth",
			Help: "GPU VRAM maximum bandwidth at max memory clock in GB/s",
		},
			labels),
		gpuTotalVram: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_total_vram",
			Help: "Total VRAM memory of the GPU (in MB)",
		},
			labels),
		gpuUsedVram: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_used_vram",
			Help: "Used VRAM memory of the GPU (in MB)",
		},
			labels),
		gpuFreeVram: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_free_vram",
			Help: "Free VRAM memory of the GPU (in MB)",
		},
			labels),
		gpuTotalVisibleVram: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_total_visible_vram",
			Help: "Total visible VRAM memory of the GPU (in MB)",
		},
			labels),
		gpuUsedVisibleVram: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_used_visible_vram",
			Help: "Used visible VRAM memory of the GPU (in MB)",
		},
			labels),
		gpuFreeVisibleVram: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_free_visible_vram",
			Help: "Free visible VRAM memory of the GPU (in MB)",
		},
			labels),
		gpuTotalGTT: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_total_gtt",
			Help: "Total graphics translation table memory of the GPU (in MB)",
		},
			labels),
		gpuUsedGTT: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_used_gtt",
			Help: "Used graphics translation table memory of the GPU (in MB)",
		},
			labels),
		gpuFreeGTT: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_free_gtt",
			Help: "Free graphics translation table memory of the GPU (in MB)",
		},
			labels),
		gpuEccCorrectTotal: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_correct_total",
			Help: "Total Correctable error count",
		},
			labels),
		gpuEccUncorrectTotal: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_uncorrect_total",
			Help: "Total Uncorrectable error count",
		},
			labels),
		gpuEccCorrectSDMA: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_correct_sdma",
			Help: "Correctable error count in SDMA block",
		},
			labels),
		gpuEccUncorrectSDMA: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_uncorrect_sdma",
			Help: "Uncorrectable error count in SDMA block",
		},
			labels),
		gpuEccCorrectGFX: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_correct_gfx",
			Help: "Correctable error count in GFX block",
		},
			labels),
		gpuEccUncorrectGFX: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_uncorrect_gfx",
			Help: "Uncorrectable error count in GFX block",
		},
			labels),
		gpuEccCorrectMMHUB: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_correct_mmhub",
			Help: "Correctable error count in MMHUB block",
		},
			labels),
		gpuEccUncorrectMMHUB: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_uncorrect_mmhub",
			Help: "Uncorrectable error count in MMHUB block",
		},
			labels),
		gpuEccCorrectATHUB: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_correct_athub",
			Help: "Correctable error count in ATHUB block",
		},
			labels),
		gpuEccUncorrectATHUB: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_uncorrect_athub",
			Help: "Uncorrectable error count in ATHUB block",
		},
			labels),
		gpuEccCorrectBIF: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_correct_bif",
			Help: "Correctable error count in BIF block",
		},
			labels),
		gpuEccUncorrectBIF: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_uncorrect_bif",
			Help: "Uncorrectable error count in BIF block",
		},
			labels),
		gpuEccCorrectHDP: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_correct_hdp",
			Help: "Correctable error count in HDP block",
		},
			labels),
		gpuEccUncorrectHDP: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_uncorrect_hdp",
			Help: "Uncorrectable error count in HDP block",
		},
			labels),
		gpuEccCorrectXgmiWAFL: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_correct_xgmi_wafl",
			Help: "Correctable error count in WAFL block",
		},
			labels),
		gpuEccUncorrectXgmiWAFL: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_uncorrect_xgmi_wafl",
			Help: "Uncorrectable error count in WAFL block",
		},
			labels),
		gpuEccCorrectDF: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_correct_df",
			Help: "Correctable error count in DF block",
		},
			labels),
		gpuEccUncorrectDF: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_uncorrect_df",
			Help: "Uncorrectable error count in DF block",
		},
			labels),
		gpuEccCorrectSMN: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_correct_smn",
			Help: "Correctable error count in SMN block",
		},
			labels),
		gpuEccUncorrectSMN: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_uncorrect_smn",
			Help: "Uncorrectable error count in SMN block",
		},
			labels),
		gpuEccCorrectSEM: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_correct_sem",
			Help: "Correctable error count in SEM block",
		},
			labels),
		gpuEccUncorrectSEM: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_uncorrect_sem",
			Help: "Uncorrectable error count in SEM block",
		},
			labels),
		gpuEccCorrectMP0: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_correct_mp0",
			Help: "Correctable error count in MP0 block",
		},
			labels),
		gpuEccUncorrectMP0: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_uncorrect_mp0",
			Help: "Uncorrectable error count in MP0 block",
		},
			labels),
		gpuEccCorrectMP1: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_correct_mp1",
			Help: "Correctable error count in MP1 block",
		},
			labels),
		gpuEccUncorrectMP1: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_uncorrect_mp1",
			Help: "Uncorrectable error count in MP1 block",
		},
			labels),
		gpuEccCorrectFUSE: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_correct_fuse",
			Help: "Correctable error count in Fuse block",
		},
			labels),
		gpuEccUncorrectFUSE: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_uncorrect_fuse",
			Help: "Uncorrectable error count in Fuse block",
		},
			labels),
		gpuEccCorrectUMC: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_correct_umc",
			Help: "Correctable error count in UMC block",
		},
			labels),
		gpuEccUncorrectUMC: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_uncorrect_umc",
			Help: "Uncorrectable error count in UMC block",
		},
			labels),
		xgmiNbrNopTx0: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_xgmi_nbr_0_nop_tx",
			Help: "NOPs sent to neighbor 0",
		},
			labels),
		xgmiNbrNopTx1: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_xgmi_nbr_1_nop_tx",
			Help: "NOPs sent to neighbor 1",
		},
			labels),
		xgmiNbrReqTx0: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_xgmi_nbr_0_req_tx",
			Help: "Outgoing requests to neighbor 0",
		},
			labels),
		xgmiNbrReqTx1: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_xgmi_nbr_1_req_tx",
			Help: "Outgoing requests to neighbor 1",
		},
			labels),
		xgmiNbrRespTx0: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_xgmi_nbr_0_resp_tx",
			Help: "Outgoing responses to neighbor 0",
		},
			labels),
		xgmiNbrRespTx1: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_xgmi_nbr_1_resp_tx",
			Help: "Outgoing responses to neighbor 1",
		},
			labels),
		xgmiNbrBeatsTx0: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_xgmi_nbr_0_beats_tx",
			Help: "Data beats sent to neighbor 0; Each beat represents 32 bytes",
		},
			labels),
		xgmiNbrBeatsTx1: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_xgmi_nbr_1_beats_tx",
			Help: "Data beats sent to neighbor 1; Each beat represents 32 bytes",
		},
			labels),
		xgmiNbrTxTput0: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_xgmi_nbr_0_tx_thrput",
			Help: "Represents the number of outbound beats (each representing 32 bytes) on link 0; Throughput = BEATS/time_running * 10^9  bytes/sec",
		},
			labels),
		xgmiNbrTxTput1: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_xgmi_nbr_1_tx_thrput",
			Help: "Represents the number of outbound beats (each representing 32 bytes) on link 1; Throughput = BEATS/time_running * 10^9  bytes/sec",
		},
			labels),
		xgmiNbrTxTput2: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_xgmi_nbr_2_tx_thrput",
			Help: "Represents the number of outbound beats (each representing 32 bytes) on link 2; Throughput = BEATS/time_running * 10^9  bytes/sec",
		},
			labels),
		xgmiNbrTxTput3: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_xgmi_nbr_3_tx_thrput",
			Help: "Represents the number of outbound beats (each representing 32 bytes) on link 3; Throughput = BEATS/time_running * 10^9  bytes/sec",
		},
			labels),
		xgmiNbrTxTput4: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_xgmi_nbr_4_tx_thrput",
			Help: "Represents the number of outbound beats (each representing 32 bytes) on link 4; Throughput = BEATS/time_running * 10^9  bytes/sec",
		},
			labels),
		xgmiNbrTxTput5: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_xgmi_nbr_5_tx_thrput",
			Help: "Represents the number of outbound beats (each representing 32 bytes) on link 5; Throughput = BEATS/time_running * 10^9  bytes/sec",
		},
			labels),
		gpuEccCorrectMCA: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_correct_mca",
			Help: "Correctable error count in MCA block",
		},
			labels),
		gpuEccUncorrectMCA: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_uncorrect_mca",
			Help: "Uncorrectable error count in MCA block",
		},
			labels),
		gpuEccCorrectVCN: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_correct_vcn",
			Help: "Correctable error count in VCN block",
		},
			labels),
		gpuEccUncorrectVCN: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_uncorrect_vcn",
			Help: "Uncorrectable error count in VCN block",
		},
			labels),
		gpuEccCorrectJPEG: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_correct_jpeg",
			Help: "Correctable error count in JPEG block",
		},
			labels),
		gpuEccUncorrectJPEG: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_uncorrect_jpeg",
			Help: "Uncorrectable error count in JPEG block",
		},
			labels),
		gpuEccCorrectIH: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_correct_ih",
			Help: "Correctable error count in IH block",
		},
			labels),
		gpuEccUncorrectIH: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_uncorrect_ih",
			Help: "Uncorrectable error count in IH block",
		},
			labels),
		gpuEccCorrectMPIO: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_correct_mpio",
			Help: "Correctable error count in MPIO block",
		},
			labels),
		gpuEccUncorrectMPIO: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_uncorrect_mpio",
			Help: "Uncorrectable error count in MPIO block",
		},
			labels),
		gpuEccDeferredTotal: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_deferred_total",
			Help: "Total accumulated deferred ECC errors across all GPU blocks",
		},
			labels),
		gpuEccDeferredSDMA: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_deferred_sdma",
			Help: "Accumulated deferred ECC errors in SDMA block",
		},
			labels),
		gpuEccDeferredGFX: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_deferred_gfx",
			Help: "Accumulated deferred ECC errors in GFX block",
		},
			labels),
		gpuEccDeferredMMHUB: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_deferred_mmhub",
			Help: "Accumulated deferred ECC errors in MMHUB block",
		},
			labels),
		gpuEccDeferredATHUB: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_deferred_athub",
			Help: "Accumulated deferred ECC errors in ATHUB block",
		},
			labels),
		gpuEccDeferredBIF: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_deferred_bif",
			Help: "Accumulated deferred ECC errors in BIF block",
		},
			labels),
		gpuEccDeferredHDP: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_deferred_hdp",
			Help: "Accumulated deferred ECC errors in HDP block",
		},
			labels),
		gpuEccDeferredXgmiWAFL: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_deferred_xgmi_wafl",
			Help: "Accumulated deferred ECC errors in XGMI WAFL block",
		},
			labels),
		gpuEccDeferredDF: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_deferred_df",
			Help: "Accumulated deferred ECC errors in DF block",
		},
			labels),
		gpuEccDeferredSMN: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_deferred_smn",
			Help: "Accumulated deferred ECC errors in SMN block",
		},
			labels),
		gpuEccDeferredSEM: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_deferred_sem",
			Help: "Accumulated deferred ECC errors in SEM block",
		},
			labels),
		gpuEccDeferredMP0: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_deferred_mp0",
			Help: "Accumulated deferred ECC errors in MP0 block",
		},
			labels),
		gpuEccDeferredMP1: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_deferred_mp1",
			Help: "Accumulated deferred ECC errors in MP1 block",
		},
			labels),
		gpuEccDeferredFUSE: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_deferred_fuse",
			Help: "Accumulated deferred ECC errors in FUSE block",
		},
			labels),
		gpuEccDeferredUMC: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_deferred_umc",
			Help: "Accumulated deferred ECC errors in UMC block",
		},
			labels),
		gpuEccDeferredMCA: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_deferred_mca",
			Help: "Accumulated deferred ECC errors in MCA block",
		},
			labels),
		gpuEccDeferredVCN: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_deferred_vcn",
			Help: "Accumulated deferred ECC errors in VCN block",
		},
			labels),
		gpuEccDeferredJPEG: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_deferred_jpeg",
			Help: "Accumulated deferred ECC errors in JPEG block",
		},
			labels),
		gpuEccDeferredIH: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_deferred_ih",
			Help: "Accumulated deferred ECC errors in IH block",
		},
			labels),
		gpuEccDeferredMPIO: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_ecc_deferred_mpio",
			Help: "Accumulated deferred ECC errors in MPIO block",
		},
			labels),
		gpuHealth: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_health",
			Help: "Health of the GPU (0 = Unhealthy | 1 = Healthy)",
		},
			labels),
		gpuXgmiLinkStatsRx: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_xgmi_link_rx",
			Help: "Accumulated XGMI Link Data Read in KB",
		},
			append([]string{"link_index"}, labels...)),
		gpuXgmiLinkStatsTx: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_xgmi_link_tx",
			Help: "Accumulated XGMI Link Data Write in KB",
		},
			append([]string{"link_index"}, labels...)),
		gpuCurrAccCtr: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_violation_current_accumulated_counter",
			Help: "current accumulated violation counter",
		},
			labels),
		gpuProcHRA: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_violation_processor_hot_residency_accumulated",
			Help: "process hot residency accumulated violation counter",
		},
			labels),
		gpuPPTRA: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_violation_ppt_residency_accumulated",
			Help: "package power tracking accumulated violation counter",
		},
			labels),
		gpuSTRA: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_violation_socket_thermal_residency_accumulated",
			Help: "socket thermal accumulated violation counter",
		},
			labels),
		gpuVRTRA: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_violation_vr_thermal_residency_accumulated",
			Help: "voltage rail accumulated violation counter",
		},
			labels),
		gpuHBMTRA: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_violation_hbm_thermal_residency_accumulated",
			Help: "HBM accumulated violation counter",
		},
			labels),
		gpuProcHRPercent: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_violation_processor_hot_residency_percentage",
			Help: "process hot residency percentage violation counter",
		},
			labels),
		gpuPPTRPercent: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_violation_ppt_residency_percentage",
			Help: "package power tracking percentage violation counter",
		},
			labels),
		gpuSTRPercent: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_violation_socket_thermal_residency_percentage",
			Help: "socket thermal percentage violation counter",
		},
			labels),
		gpuVRTRPercent: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_violation_vr_thermal_residency_percentage",
			Help: "voltage rail percentage violation counter",
		},
			labels),
		gpuHBMTRPercent: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_violation_hbm_thermal_residency_percentage",
			Help: "HBM percentage violation counter",
		},
			labels),
		gpuGfxBelowHostLimitPowerAcc: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_violation_gfx_clock_below_host_limit_power_accumulated",
			Help: "GFX clock below host limit power accumulated violation counter",
		},
			append([]string{"xcc_index"}, labels...)),
		gpuGfxBelowHostLimitTHMAcc: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_violation_gfx_clock_below_host_limit_thermal_accumulated",
			Help: "GFX clock below host limit thermal accumulated violation counter",
		},
			append([]string{"xcc_index"}, labels...)),
		gpuGfxLowUtilizationAcc: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_violation_low_utilization_accumulated",
			Help: "GPU low utilization accumulated violation counter",
		},
			append([]string{"xcc_index"}, labels...)),
		gpuGfxBelowHostLimitTotalAcc: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_violation_gfx_clock_below_host_limit_total_accumulated",
			Help: "GFX clock below host limit total accumulated violation counter",
		},
			append([]string{"xcc_index"}, labels...)),
		gpuGfxBelowHostLimitPowerPercent: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_violation_gfx_clock_below_host_limit_power_percentage",
			Help: "GFX clock below host limit power percentage violation counter",
		},
			append([]string{"xcc_index"}, labels...)),
		gpuGfxBelowHostLimitTHMPercent: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_violation_gfx_clock_below_host_limit_thermal_percentage",
			Help: "GFX clock below host limit thermal percentage violation counter",
		},
			append([]string{"xcc_index"}, labels...)),
		gpuGfxLowUtilizationPercent: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_violation_low_utilization_percentage",
			Help: "GPU utilization percentage violation counter",
		},
			append([]string{"xcc_index"}, labels...)),
		gpuGfxBelowHostLimitTotalPercent: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_violation_gfx_clock_below_host_limit_total_percentage",
			Help: "GFX clock below host limit total percentage violation counter",
		},
			append([]string{"xcc_index"}, labels...)),
		gpuGfxBusyInst: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_gfx_busy_instantaneous",
			Help: "Gfx busy instantaneous per accelerated compute processor(xcp) per compute core (xcc), as per partitioning of the system",
		},
			append([]string{"xcc_index"}, labels...)),
		gpuVcnBusyInst: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_vcn_busy_instantaneous",
			Help: "Vcn busy instantaneous per accelerated compute processor(xcp) per compute core (xcc), as per partitioning of the system",
		},
			append([]string{"xcc_index"}, labels...)),
		gpuJpegBusyInst: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_jpeg_busy_instantaneous",
			Help: "Jpeg busy instantaneous per accelerated compute processor(xcp) per compute core (xcc), as per partitioning of the system",
		},
			append([]string{"xcc_index"}, labels...)),
		gpuGrbmGuiActivity: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_grbm_gui_active",
			Help: "Number of GPU active cycles",
		},
			labels),
		gpuSqWaves: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_sq_waves",
			Help: "Number of wavefronts dispatched to sequencers, including both new and restored wavefronts",
		},
			labels),
		gpuGrbmCount: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_grbm_count",
			Help: "Number of free-running GPU cycles",
		},
			labels),
		gpuGPUUtil: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_gui_util_percent",
			Help: "Percentage of the time that GUI is active",
		},
			labels),
		gpuFetchSize: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_fetch_size",
			Help: "The total kilobytes fetched from the video memory. This is measured with all extra fetches and any cache or memory effects taken into account",
		},
			labels),
		gpuWriteSize: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_write_size",
			Help: "The total kilobytes written to the video memory. This is measured with all extra fetches and any cache or memory effects taken into account",
		},
			labels),
		gpuTotal16Ops: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_total_16_ops",
			Help: "The number of 16 bits OPS executed",
		},
			labels),
		gpuTotal32Ops: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_total_32_ops",
			Help: "The number of 32 bits OPS executed",
		},
			labels),
		gpuTotal64Ops: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_total_64_ops",
			Help: "The number of 64 bits OPS executed",
		},
			labels),
		gpuCpcStatBusy: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpc_cpc_stat_busy",
			Help: "Number of cycles command processor-compute is busy",
		},
			labels),
		gpuCpcStatIdle: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpc_cpc_stat_idle",
			Help: "Number of cycles command processor-compute is idle",
		},
			labels),
		gpuCpcStatStall: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpc_cpc_stat_stall",
			Help: "Number of cycles command processor-compute is stalled",
		},
			labels),
		gpuCpcTciuBusy: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpc_cpc_tciu_busy",
			Help: "Number of cycles command processor-compute texture cache interface unit interface is busy",
		},
			labels),
		gpuCpcTciuIdle: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpc_cpc_tciu_idle",
			Help: "Number of cycles command processor-compute texture cache interface unit interface is idle",
		},
			labels),
		gpuCpcUtcl2iuBusy: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpc_cpc_utcl2iu_busy",
			Help: "Number of cycles command processor-compute unified translation cache (L2) interface is busy",
		},
			labels),
		gpuCpcUtcl2iuIdle: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpc_cpc_utcl2iu_idle",
			Help: "Number of cycles command processor-compute unified translation cache (L2) interface is idle",
		},
			labels),
		gpuCpcUtcl2iuStall: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpc_cpc_utcl2iu_stall",
			Help: "Number of cycles command processor-compute unified translation cache (L2) interface is stalled",
		},
			labels),
		gpuCpcME1BusyForPacketDecode: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpc_me1_busy_for_packet_decode",
			Help: "Number of cycles command processor-compute micro engine is busy decoding packets",
		},
			labels),
		gpuCpcME1Dc0SpiBusy: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpc_me1_dc0_spi_busy",
			Help: "Number of cycles command processor-compute micro engine processor is busy",
		},
			labels),
		gpuCpcUtcl1StallOnTranslation: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpc_utcl1_stall_on_translation",
			Help: "Number of cycles one of the unified translation caches (L1) is stalled waiting on translation",
		},
			labels),
		gpuCpcAlwaysCount: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpc_always_count",
			Help: "CPC Always Count",
		},
			labels),
		gpuCpcAdcValidChunkNotAvail: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpc_adc_valid_chunk_not_avail",
			Help: "CPC ADC valid chunk not available when dispatch walking is in progress at multi-xcc mode",
		},
			labels),
		gpuCpcAdcDispatchAllocDone: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpc_adc_dispatch_alloc_done",
			Help: "CPC ADC dispatch allocation done",
		},
			labels),
		gpuCpcAdcValidChunkEnd: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpc_adc_valid_chunk_end",
			Help: "CPC ADC cralwer valid chunk end at multi-xcc mode",
		},
			labels),
		gpuCpcSynFifoFullLevel: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpc_sync_fifo_full_level",
			Help: "CPC SYNC FIFO full last cycles",
		},
			labels),
		gpuCpcSynFifoFull: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpc_sync_fifo_full",
			Help: "CPC SYNC FIFO full times",
		},
			labels),
		gpuCpcGdBusy: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpc_gd_busy",
			Help: "CPC ADC busy",
		},
			labels),
		gpuCpcTgSend: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpc_tg_send",
			Help: "CPC ADC thread group send",
		},
			labels),
		gpuCpcWalkNextChunk: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpc_walk_next_chunk",
			Help: "CPC ADC walking next valid chunk at multi-xcc mode",
		},
			labels),
		gpuCpcStalledBySe0Spi: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpc_stalled_by_se0_spi",
			Help: "CPC ADC csdata stalled by SE0SPI",
		},
			labels),
		gpuCpcStalledBySe1Spi: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpc_stalled_by_se1_spi",
			Help: "CPC ADC csdata stalled by SE1SPI",
		},
			labels),
		gpuCpcStalledBySe2Spi: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpc_stalled_by_se2_spi",
			Help: "CPC ADC csdata stalled by SE2SPI",
		},
			labels),
		gpuCpcStalledBySe3Spi: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpc_stalled_by_se3_spi",
			Help: "CPC ADC csdata stalled by SE3SPI",
		},
			labels),
		gpuCpcLteAll: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpc_lte_all",
			Help: "CPC Sync counter LteAll, only Master XCD cares LteAll",
		},
			labels),
		gpuCpcSyncWrreqFifoBusy: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpc_sync_wrreq_fifo_busy",
			Help: "CPC Sync Counter Request Fifo is not empty",
		},
			labels),
		gpuCpcCaneBusy: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpc_cane_busy",
			Help: "CPC CANE bus busy, means there are inflight sync counter requests",
		},
			labels),
		gpuCpcCaneStall: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpc_cane_stall",
			Help: "CPC Sync counter sending is stalled by CANE",
		},
			labels),
		gpuCpfCmpUtcl1StallOnTrnsalation: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpf_cmp_utcl1_stall_on_translation",
			Help: "One of the Compute UTCL1s is stalled waiting on translation, XNACK or PENDING response",
		},
			labels),
		gpuCpfStatBusy: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpf_cpf_stat_busy",
			Help: "CPF Busy",
		},
			labels),
		gpuCpfStatIdle: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpf_cpf_stat_idle",
			Help: "CPF Idle",
		},
			labels),
		gpuCpfStatStall: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpf_cpf_stat_stall",
			Help: "CPF Stalled",
		},
			labels),
		gpuCpfStatTciuBusy: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpf_cpf_tciu_busy",
			Help: "CPF TCIU interface Busy",
		},
			labels),
		gpuCpfStatTciuIdle: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpf_cpf_tciu_idle",
			Help: "CPF TCIU interface Idle",
		},
			labels),
		gpuCpfStatTciuStall: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_cpf_cpf_tciu_stall",
			Help: "CPF TCIU interface Stalled waiting on Free, Tags",
		},
			labels),
		gpuOccPercent: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_occupancy_percent",
			Help: "GPU Occupancy as % of maximum",
		},
			labels),
		gpuTensorActivePercent: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_tensor_active_percent",
			Help: "MFMA Utililization Unit: percent",
		},
			labels),
		gpuValuPipeIssueUtil: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_valu_pipe_issue_util",
			Help: "Percentage of the time that GUI is active",
		},
			labels),
		gpuSMActive: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_sm_active",
			Help: "The percentage of GPUTime vector ALU instructions are processed. Value range: 0% (bad) to 100% (optimal)",
		},
			labels),
		gpuOccElapsed: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_occupancy_elapsed",
			Help: "Number of GPU active cycles",
		},
			labels),
		gpuOccPerActiveCU: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_occupancy_per_active_cu",
			Help: "Mean occupancy per active compute unit",
		},
			labels),
		gpuMeanOccPerCU: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_occupancy_per_cu",
			Help: "Mean occupancy per compute unit",
		},
			labels),
		gpuSimdActive: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_prof_simd_utilization",
			Help: "Fraction of time the SIMDs are being utilized [0,1]",
		},
			labels),
		gpuPcieRx: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pcie_rx",
			Help: "Accumulated bytes received from the PCIe link",
		},
			labels),
		gpuPcieTx: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pcie_tx",
			Help: "Accumulated bytes transmitted to the PCIe link",
		},
			labels),
		gpuPcieBidirBandwidth: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pcie_bidirectional_bandwidth",
			Help: "Accumulated bandwidth on PCIe link in GB/sec",
		},
			labels),
		gpuAfidErrors: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_afid_errors",
			Help: "Last Occurred RAS Event associated AMD Field Identifier list",
		},
			append([]string{"severity", "afid_index"}, labels...)),
		gpuProcessCuOcc: *prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gpu_process_cu_occupancy",
			Help: "Compute Unit occupancy for a process in percent",
		},
			append([]string{"process_id"}, labels...)),
	}
	ga.initFieldMetricsMap()

}

func (ga *GPUAgentGPUClient) initFieldRegistration() error {
	if ga.useSnapshotStoreServing() || ga.useHighResStoreServing() {
		// Verification mode: serve GPU /metrics from the snapshot store instead of
		// the GaugeVecs. Non-high-res feeds the store per scrape (singleflight
		// mirror); high-res feeds it from the GPUWatch stream writer. In both, the
		// GaugeVecs are left unregistered so output comes solely from the store
		// collector. Registered raw (not via RegisterMetric) because the
		// collector's descriptors already carry the configured metric prefix.
		return ga.gpuHandler.mh.GetRegistry().Register(&gpuStoreCollector{ga: ga})
	}
	for field, enabled := range ga.exportFieldMap {
		if !enabled {
			continue
		}
		prommetric, ok := ga.fieldMetricsMap[field]
		if !ok {
			logger.Log.Printf("invalid field found ignore %v", field)
			continue
		}
		if err := ga.gpuHandler.mh.RegisterMetric(prommetric.Metric); err != nil {
			logger.Log.Printf("Field %v registration failed with err : %v", field, err)
		}
	}

	return nil
}

func (ga *GPUAgentGPUClient) InitConfigs() error {
	logger.Log.Printf("Initializing GPU Agent GPU Client configs")
	filedConfigs := ga.gpuHandler.mh.GetGPUMetricsConfig()

	ga.fl.Reset()
	ga.initCustomLabels(filedConfigs)
	ga.initLabelConfigs(filedConfigs)
	ga.initFieldConfig(filedConfigs)
	ga.InitPodExtraLabels(filedConfigs)
	ga.initProfilerMetrics(filedConfigs)
	ga.initAfidMetrics(filedConfigs)
	ga.initGPUSelectorConfig(filedConfigs)
	ga.initPrometheusMetrics()
	ga.initProfilerMetricsField()
	ga.initGPUGetFilter()
	err := ga.initFieldRegistration()
	// Seed the always-on node-level gpu_nodes_total so it is present on scrape #1,
	// before the first fetch.
	ga.seedGPUNodeTotal()
	return err
}

// initGPUGetFilter derives the GPUGet filter once from the loaded config and
// caches it for reuse by cacheRead.
func (ga *GPUAgentGPUClient) initGPUGetFilter() {
	ga.gCache.Lock()
	ga.gCache.gpuGetFilter = ga.buildGPUGetFilter()
	ga.gCache.Unlock()
}

func getGPURenderId(gpu *amdgpu.GPU) string {
	if gpu != nil && gpu.Status != nil {
		return fmt.Sprintf("%v", gpu.Status.DRMRenderId)
	}
	return ""
}

func getGPUCardId(gpu *amdgpu.GPU) string {
	if gpu != nil && gpu.Status != nil {
		return fmt.Sprintf("%v", gpu.Status.DRMCardId)
	}
	return ""
}

func getGPUNodeId(gpu *amdgpu.GPU) string {
	if gpu != nil && gpu.Status != nil {
		return fmt.Sprintf("%v", gpu.Status.NodeId)
	}
	return ""
}

func getPCIeBusID(gpu *amdgpu.GPU) string {
	if gpu != nil && gpu.Status != nil && gpu.Status.PCIeStatus != nil {
		return strings.ToLower(gpu.Status.PCIeStatus.PCIeBusId)
	}
	return ""
}

func getGPUInstanceID(gpu *amdgpu.GPU) int {
	return int(gpu.Status.Index)
}

func getGPUInstanceIDString(gpu *amdgpu.GPU) string {
	if gpu != nil && gpu.Status != nil {
		return fmt.Sprintf("%v", gpu.Status.Index)
	}
	return ""
}

// getGPUHIPID returns the GPU's ROCm device index as reported by gpuagent
// (amdsmi hip_id), or "NA" when amdsmi does not report one or gpuagent does
// not send the field.
func getGPUHIPID(gpu *amdgpu.GPU) string {
	status := gpu.GetStatus()
	if status == nil || status.HIPId == nil || *status.HIPId == math.MaxUint32 {
		return "NA"
	}
	return fmt.Sprintf("%v", *status.HIPId)
}

func getGPUUUID(gpu *amdgpu.GPU) string {
	if gpu != nil && gpu.Spec != nil {
		return utils.UUIDToString(gpu.Spec.Id)
	}
	return ""
}

func (ga *GPUAgentGPUClient) UpdateStaticMetrics(ctx context.Context) error {
	if ga.gpuHandler.mh.IsHighResolution() {
		// High-resolution mode: GPU metadata, labels, and gauges are driven by
		// the GPUWatch stream (StartHighResStream). Skip the init-time GPUGet
		// population so the pull path shows only streamed fields (otherwise the
		// full set would persist, since the per-scrape reset is gated).
		return nil
	}
	// send the req to gpuclient
	resp, partitionMap, err := ga.getGPUs(ga.gCache.gpuGetFilter, &ga.gCache.metricsCache)
	if err != nil {
		return err
	}
	if resp != nil && resp.ApiStatus != 0 {
		logger.Log.Printf("resp status :%v", resp.ApiStatus)
		return fmt.Errorf("%v", resp.ApiStatus)
	}
	ga.initGPUMetadata(resp.Response)
	wls, err := ga.currentWorkloads()
	if err != nil {
		logger.Log.Printf("Error listing workloads: %v", err)
	}
	pmetrics, err := ga.getProfilerMetrics(ctx)
	if err != nil {
		//continue as this may not be available at this time
		pmetrics = nil
	}

	podInfo, _ := ga.FetchPodInfoForNode()
	// Guard the write: populateLabelsFromGPU reads k8PodInfoMap under
	// labelMapMu.RLock from the concurrent high-res workload-label ticker.
	ga.setK8PodInfoMap(podInfo)
	nonGpuLabels := ga.populateLabelsFromGPU(nil, nil, nil)
	ga.metrics.gpuNodesTotal.With(nonGpuLabels).Set(float64(len(resp.Response)))
	// do this only once as the health monitoring thread will
	// update periodically. this is required only for first state
	// of the metrics pull response from prometheus
	newGPUState := ga.processEccErrorMetrics(resp.Response, wls)
	_ = ga.updateNewHealthState(newGPUState)
	for _, gpu := range resp.Response {
		var gpuProfMetrics map[string]float64
		// if available use the data
		if pmetrics != nil {
			gpuid := getGPURenderId(gpu)
			//nolint
			gpuProfMetrics, _ = pmetrics[gpuid]
		}
		ga.updateGPUInfoToMetrics(wls, gpu, partitionMap, gpuProfMetrics, nil)
	}
	ga.fl.SetFilterDone()
	return nil
}

func (ga *GPUAgentGPUClient) UpdateMetricsStats(ctx context.Context) error {
	if ga.useHighResStoreServing() {
		// High-res store serving: the store is fed continuously by the GPUWatch
		// stream writer (applyWatchSnapshot), so a per-scrape GPUGet pull would
		// both duplicate the hardware read and write a second, differently-keyed
		// device slot. Serve from the store as-is.
		return nil
	}
	return ga.fetchMetricsOnce(ctx)
}

func (ga *GPUAgentGPUClient) QueryMetrics() (interface{}, error) {
	// High-res: the only GPU object available without a concurrent getGPUs (which
	// would race the sole-caller stream) is the subscribe-time snapshot, whose
	// gpu.Stats (temps, power, ECC) are frozen at subscribe. NPD (amd-gpu-health)
	// turns those into node conditions, so serving them would silently miss a GPU
	// that overheats or accrues ECC errors after subscribe. Fresh telemetry lives
	// in the snapshot store and already drives the device-plugin health path
	// (processEccHealthFromStore); disable the stale /gpumetrics live query here
	// rather than serve frozen stats, mirroring QueryInbandRASErrors.
	// TODO: overlay fresh store values onto gpu.Stats to re-enable NPD in high-res.
	if ga.useHighResStoreServing() {
		return nil, fmt.Errorf("/gpumetrics live query is disabled in high-resolution mode")
	}
	// NPD reads the full GPU object but always skips the process list.
	resp, _, err := ga.getGPUs(&amdgpu.GPUGetFilter{SkipProcessStatus: true}, &ga.gCache.npdCache)
	if err != nil {
		logger.Log.Printf("querymetrics - get gpus returned error:%v", err)
		return nil, err
	}
	return resp, nil
}

func (ga *GPUAgentGPUClient) GetDeviceType() globals.DeviceType {
	return globals.GPUDevice
}

func (ga *GPUAgentGPUClient) QueryInbandRASErrors(severity string) (interface{}, error) {
	// In-band RAS (CPER) is disabled in high-res: the CPER poll is an amd-smi call
	// that would race the GPUWatch stream, and CPER health is not evaluated here.
	if ga.useHighResStoreServing() {
		return nil, fmt.Errorf("in-band RAS query is disabled in high-resolution mode")
	}
	var resp *amdgpu.GPUCPERGetResponse
	var err error
	resp, err = ga.getGPUCPER(severity)
	if err != nil {
		logger.Log.Printf("query inband ras errors returned error:%v", err)
		return nil, err
	}
	return resp, nil
}

// getWorkloadsString returns the list of workloads associated with the given GPU in following
// formats
// kubernetes job  - "pod:pod_name, namespace: pod_namespace,container: container_name"
// slurm job       - "id: job_id, user: job_user, partition: job_partition", cluster: job_cluster

func (ga *GPUAgentGPUClient) getWorkloadsListString(wls map[string]scheduler.Workload, gpuID string) []string {
	associatedWorkloads := []string{}

	schedulerJobs := ga.getWorkloadInfo(wls, gpuID)
	for _, wl := range schedulerJobs {
		if wl == nil {
			continue
		}
		associatedWorkloads = append(associatedWorkloads, wl.String())
	}
	return associatedWorkloads
}

func (ga *GPUAgentGPUClient) getWorkloadInfo(wls map[string]scheduler.Workload, gpuID string) []*scheduler.Workload {
	associatedWorkloads := []*scheduler.Workload{}
	gpuMeta, err := ga.GetGPUMeta(gpuID)
	if err != nil {
		return associatedWorkloads
	}

	// DRA device name support
	if draKey := gpuMeta.DRAKey; draKey != "" {
		if workload, ok := wls[draKey]; ok {
			associatedWorkloads = append(associatedWorkloads, &workload)
		}
	}

	// populate with workload info from different keys to make sure we cover
	// all the possible scenarios based on the environment setup and scheduler configurations
	if workload, ok := wls[gpuMeta.PCIeBusId]; ok {
		associatedWorkloads = append(associatedWorkloads, &workload)
	}

	if workload, ok := wls[gpuMeta.DeviceName]; ok {
		associatedWorkloads = append(associatedWorkloads, &workload)
	}

	if workload, ok := wls[gpuMeta.RenderID]; ok {
		associatedWorkloads = append(associatedWorkloads, &workload)
	}

	if workload, ok := wls[gpuMeta.GPUID]; ok {
		associatedWorkloads = append(associatedWorkloads, &workload)
	}
	return associatedWorkloads
}

func (ga *GPUAgentGPUClient) populateLabelsFromGPU(
	wls map[string]scheduler.Workload,
	gpu *amdgpu.GPU,
	partitionMap map[string]*amdgpu.GPU) map[string]string {
	ga.labelMapMu.RLock()
	defer ga.labelMapMu.RUnlock()
	var podInfo scheduler.PodResourceInfo
	var jobInfo scheduler.JobInfo

	if jobInfos := ga.getWorkloadInfo(wls, getGPUInstanceIDString(gpu)); jobInfos != nil {
		for _, wl := range jobInfos {
			if wl == nil {
				continue
			}
			switch wl.Type {
			case scheduler.Kubernetes:
				podInfo = wl.Info.(scheduler.PodResourceInfo)
			case scheduler.Slurm:
				jobInfo = wl.Info.(scheduler.JobInfo)
			}
		}
	}

	labels := make(map[string]string)
	var parentPartition *amdgpu.GPU

	if partitionMap != nil && gpu != nil && gpu.Status.PCIeStatus != nil {
		gpuPcieAddr := strings.ToLower(gpu.Status.PCIeStatus.PCIeBusId)
		pcieBaseAddr := utils.GetPCIeBaseAddress(gpuPcieAddr)
		if p, ok := partitionMap[pcieBaseAddr]; ok {
			parentPartition = p
		}
	}

	for ckey, enabled := range ga.exportLabels {
		if !enabled {
			continue
		}
		key := strings.ToLower(ckey)
		switch ckey {
		case exportermetrics.GPUMetricLabel_GPU_UUID.String():
			if gpu != nil {
				labels[key] = getGPUUUID(gpu)
			}
		case exportermetrics.GPUMetricLabel_GPU_ID.String():
			if gpu != nil {
				labels[key] = getGPUInstanceIDString(gpu)
			}
		case exportermetrics.GPUMetricLabel_HIP_ID.String():
			if gpu != nil {
				labels[key] = getGPUHIPID(gpu)
			}
		case exportermetrics.MetricLabel_CARD_SERIES.String():
			if gpu != nil {
				if parentPartition != nil {
					labels[key] = parentPartition.Status.CardSeries
				} else {
					labels[key] = gpu.Status.CardSeries
				}
			}
		case exportermetrics.GPUMetricLabel_PRODUCT_NAME.String():
			if gpu != nil {
				status := gpu.Status
				if parentPartition != nil {
					status = parentPartition.Status
				}
				labels[key] = utils.GPUProductName(status.GetCardSeries(), status.GetMarketName())
			}
		case exportermetrics.MetricLabel_CARD_MODEL.String():
			if gpu != nil {
				var model string
				if parentPartition != nil {
					model = parentPartition.Status.CardModel
				} else {
					model = gpu.Status.CardModel
				}
				// Fall back to CardSeries when CardModel is empty (e.g. Radeon GPUs)
				if model == "" {
					if parentPartition != nil {
						model = parentPartition.Status.CardSeries
					} else {
						model = gpu.Status.CardSeries
					}
				}
				labels[key] = model
			}
		case exportermetrics.MetricLabel_CARD_VENDOR.String():
			if gpu != nil {
				if parentPartition != nil {
					labels[key] = parentPartition.Status.CardVendor
				} else {
					labels[key] = gpu.Status.CardVendor
				}
			}
		case exportermetrics.MetricLabel_DRIVER_VERSION.String():
			if gpu != nil {
				labels[key] = gpu.Status.DriverVersion
			}
		case exportermetrics.MetricLabel_VBIOS_VERSION.String():
			if gpu != nil {
				labels[key] = gpu.Status.VBIOSVersion
			}
		case exportermetrics.MetricLabel_POD.String():
			if gpu != nil {
				labels[key] = podInfo.Pod
			}
		case exportermetrics.MetricLabel_NAMESPACE.String():
			if gpu != nil {
				labels[key] = podInfo.Namespace
			}
		case exportermetrics.MetricLabel_CONTAINER.String():
			if gpu != nil {
				labels[key] = podInfo.Container
			}
		case exportermetrics.MetricLabel_POD_UUID.String():
			if gpu != nil {
				labels[key] = utils.GetPodUID(&podInfo, ga.k8PodInfoMap)
			}
		case exportermetrics.MetricLabel_JOB_ID.String():
			if gpu != nil {
				labels[key] = jobInfo.Id
			}
		case exportermetrics.MetricLabel_JOB_USER.String():
			if gpu != nil {
				labels[key] = jobInfo.User
			}
		case exportermetrics.MetricLabel_JOB_PARTITION.String():
			if gpu != nil {
				labels[key] = jobInfo.Partition
			}
		case exportermetrics.MetricLabel_JOB_ACCOUNT.String():
			if gpu != nil {
				labels[key] = jobInfo.Account
			}
		case exportermetrics.MetricLabel_CLUSTER_NAME.String():
			if gpu != nil {
				labels[key] = jobInfo.Cluster
			}
		case exportermetrics.MetricLabel_SERIAL_NUMBER.String():
			if gpu != nil {
				if parentPartition != nil {
					labels[key] = parentPartition.Status.SerialNum
				} else {
					labels[key] = gpu.Status.SerialNum
				}
			}
		case exportermetrics.MetricLabel_HOSTNAME.String():
			labels[key] = ga.staticHostLabels[exportermetrics.MetricLabel_HOSTNAME.String()]
		case exportermetrics.GPUMetricLabel_GPU_PARTITION_ID.String():
			if gpu != nil {
				if gpu.Status.PartitionId == math.MaxUint32 {
					labels[key] = "NA"
				} else {
					labels[key] = fmt.Sprintf("%v", gpu.Status.PartitionId)
				}
			}
		case exportermetrics.GPUMetricLabel_GPU_COMPUTE_PARTITION_TYPE.String():
			if gpu != nil {
				partitionType := gpu.Spec.ComputePartitionType
				if parentPartition != nil {
					partitionType = parentPartition.Spec.ComputePartitionType
				}
				trimmedValue := utils.NormalizeStringWithoutPrefix(partitionType.String(), "GPU_COMPUTE_PARTITION_TYPE_")
				labels[key] = trimmedValue
			}
		case exportermetrics.GPUMetricLabel_GPU_MEMORY_PARTITION_TYPE.String():
			if gpu != nil {
				partitionType := gpu.Spec.MemoryPartitionType
				if parentPartition != nil {
					partitionType = parentPartition.Spec.MemoryPartitionType
				}
				trimmedValue := utils.NormalizeStringWithoutPrefix(partitionType.String(), "GPU_MEMORY_PARTITION_TYPE_")
				labels[key] = trimmedValue
			}
		case exportermetrics.GPUMetricLabel_KFD_PROCESS_ID.String():
			if gpu != nil {
				if len(gpu.Status.KFDProcessId) > 0 {
					sort.SliceStable(gpu.Status.KFDProcessId, func(i, j int) bool {
						return gpu.Status.KFDProcessId[i] < gpu.Status.KFDProcessId[j]
					})
					processIds := make([]string, len(gpu.Status.KFDProcessId))
					for i, pid := range gpu.Status.KFDProcessId {
						processIds[i] = fmt.Sprintf("%v", pid)
					}
					labels[key] = strings.Join(processIds, ",")
				} else {
					labels[key] = ""
				}
			}
		case exportermetrics.GPUMetricLabel_DEPLOYMENT_MODE.String():
			if gpu != nil {
				virtualizationMode := gpu.Status.VirtualizationMode
				trimmedValue := utils.NormalizeStringWithoutPrefix(virtualizationMode.String(), "GPU_VIRTUALIZATION_MODE_")
				labels[key] = utils.VirtualizationModeToDeploymentMode(trimmedValue)
			}
		default:
			logger.Log.Printf("Invalid label is ignored %v", key)
		}
	}

	// Add extra pod labels only if config has mapped any
	if gpu != nil && len(ga.extraPodLabelsMap) > 0 {
		podLabels := utils.GetPodLabels(&podInfo, ga.k8PodInfoMap)
		for prometheusPodlabel, k8Podlabel := range ga.extraPodLabelsMap {
			label := strings.ToLower(prometheusPodlabel)
			labels[label] = podLabels[k8Podlabel]
		}
	}

	// Add custom labels
	for label, value := range ga.customLabelMap {
		labels[label] = value
	}
	return labels
}

func (ga *GPUAgentGPUClient) exporterEnabledGPU(instance int) bool {
	if len(ga.gpuSelectorMap) == 0 {
		return true
	}
	_, enabled := ga.gpuSelectorMap[instance]
	return enabled

}

func (ga *GPUAgentGPUClient) updateGPUInfoToMetrics(
	wls map[string]scheduler.Workload,
	gpu *amdgpu.GPU,
	partitionMap map[string]*amdgpu.GPU,
	profMetrics map[string]float64,
	cperEntryMap map[string]*amdgpu.CPEREntry,
) {
	if !ga.exporterEnabledGPU(getGPUInstanceID(gpu)) {
		return
	}

	labels := ga.populateLabelsFromGPU(wls, gpu, partitionMap)
	labelsWithIndex := ga.populateLabelsFromGPU(wls, gpu, partitionMap)
	status := gpu.Status
	stats := gpu.Stats

	// export health state only if available
	gpuid := fmt.Sprintf("%v", getGPUInstanceID(gpu))
	if hstate, ok := ga.healthState[gpuid]; ok {
		if hstate.Health == strings.ToLower(metricssvc.GPUHealth_HEALTHY.String()) {
			ga.metrics.gpuHealth.With(labels).Set(1)
		} else {
			ga.metrics.gpuHealth.With(labels).Set(0)
		}
	}
	gpuuuid := getGPUUUID(gpu)

	if !utils.IsNonZeroValue(stats.PackagePower) {
		ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_PACKAGE_POWER.String())
	}
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuPackagePower, exportermetrics.GPUMetricField_GPU_PACKAGE_POWER.String(),
		labels, stats.PackagePower)
	if !utils.IsNonZeroValue(stats.AvgPackagePower) {
		ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_AVERAGE_PACKAGE_POWER.String())
	}
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuAvgPkgPower, exportermetrics.GPUMetricField_GPU_AVERAGE_PACKAGE_POWER.String(),
		labels, stats.AvgPackagePower)
	if !utils.IsNonZeroValue(stats.UbbPower) {
		ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_UBB_POWER.String())
	}
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuUbbPower, exportermetrics.GPUMetricField_GPU_UBB_POWER.String(),
		labels, stats.UbbPower)

	// gpu temp stats
	tempStats := stats.Temperature
	if tempStats != nil {
		if !utils.IsNonZeroValue(tempStats.EdgeTemperature) {
			ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_EDGE_TEMPERATURE.String())
		}
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEdgeTemp, exportermetrics.GPUMetricField_GPU_EDGE_TEMPERATURE.String(),
			labels, tempStats.EdgeTemperature)
		if !utils.IsNonZeroValue(tempStats.JunctionTemperature) {
			ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_JUNCTION_TEMPERATURE.String())
		}
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuJunctionTemp, exportermetrics.GPUMetricField_GPU_JUNCTION_TEMPERATURE.String(),
			labels, tempStats.JunctionTemperature)
		if !utils.IsNonZeroValue(tempStats.MemoryTemperature) {
			ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_MEMORY_TEMPERATURE.String())
		}
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuMemoryTemp, exportermetrics.GPUMetricField_GPU_MEMORY_TEMPERATURE.String(),
			labels, tempStats.MemoryTemperature)

		if len(tempStats.HBMTemperature) == 0 {
			ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_HBM_TEMPERATURE.String())
		}
		for j, temp := range tempStats.HBMTemperature {
			labelsWithIndex["hbm_index"] = fmt.Sprintf("%v", j)
			if j == 0 && (!utils.IsValueApplicable(temp) || !utils.IsNonZeroValue(temp)) {
				ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_HBM_TEMPERATURE.String())
				break
			} else if utils.IsValueApplicable(temp) && utils.IsNonZeroValue(temp) {
				ga.metrics.gpuHBMTemp.With(labelsWithIndex).Set(float64(temp))
			}
		}
		delete(labelsWithIndex, "hbm_index")
	}

	// gpu usage
	gpuUsage := stats.Usage
	if gpuUsage != nil {
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuGFXActivity, exportermetrics.GPUMetricField_GPU_GFX_ACTIVITY.String(),
			labels, gpuUsage.GFXActivity)
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuUMCActivity, exportermetrics.GPUMetricField_GPU_UMC_ACTIVITY.String(),
			labels, gpuUsage.UMCActivity)
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuMMAActivity, exportermetrics.GPUMetricField_GPU_MMA_ACTIVITY.String(),
			labels, gpuUsage.MMActivity)
		if len(gpuUsage.VCNActivity) == 0 {
			ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_VCN_ACTIVITY.String())
		}
		for j, act := range gpuUsage.VCNActivity {
			labelsWithIndex["vcn_index"] = fmt.Sprintf("%v", j)
			if j == 0 && !utils.IsValueApplicable(act) {
				ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_VCN_ACTIVITY.String())
				break
			} else if utils.IsValueApplicable(act) {
				ga.metrics.gpuVCNActivity.With(labelsWithIndex).Set(float64(act))
			}
		}
		delete(labelsWithIndex, "vcn_index")

		if len(gpuUsage.JPEGActivity) == 0 {
			ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_JPEG_ACTIVITY.String())
		}
		for j, act := range gpuUsage.JPEGActivity {
			labelsWithIndex["jpeg_index"] = fmt.Sprintf("%v", j)
			if j == 0 && !utils.IsValueApplicable(act) {
				ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_JPEG_ACTIVITY.String())
				break
			} else if utils.IsValueApplicable(act) {
				ga.metrics.gpuJPEGActivity.With(labelsWithIndex).Set(float64(act))
			}
		}
		delete(labelsWithIndex, "jpeg_index")

		if len(gpuUsage.GFXBusyInst) == 0 {
			ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_GFX_BUSY_INSTANTANEOUS.String())
		}
		for j, act := range gpuUsage.GFXBusyInst {
			labelsWithIndex["xcc_index"] = fmt.Sprintf("%v", j)
			if j == 0 && !utils.IsValueApplicable(act) {
				ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_GFX_BUSY_INSTANTANEOUS.String())
				break
			} else if utils.IsValueApplicable(act) {
				ga.metrics.gpuGfxBusyInst.With(labelsWithIndex).Set(float64(act))
			}
		}

		if len(gpuUsage.VCNBusyInst) == 0 {
			ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_VCN_BUSY_INSTANTANEOUS.String())
		}
		for j, act := range gpuUsage.VCNBusyInst {
			labelsWithIndex["xcc_index"] = fmt.Sprintf("%v", j)
			if j == 0 && !utils.IsValueApplicable(act) {
				ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_VCN_BUSY_INSTANTANEOUS.String())
				break
			} else if utils.IsValueApplicable(act) {
				ga.metrics.gpuVcnBusyInst.With(labelsWithIndex).Set(float64(act))
			}
		}

		if len(gpuUsage.JPEGBusyInst) == 0 {
			ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_JPEG_BUSY_INSTANTANEOUS.String())
		}
		for j, act := range gpuUsage.JPEGBusyInst {
			labelsWithIndex["xcc_index"] = fmt.Sprintf("%v", j)
			if j == 0 && !utils.IsValueApplicable(act) {
				ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_JPEG_BUSY_INSTANTANEOUS.String())
				break
			} else if utils.IsValueApplicable(act) {
				ga.metrics.gpuJpegBusyInst.With(labelsWithIndex).Set(float64(act))
			}
		}
		delete(labelsWithIndex, "xcc_index")
	}

	volt := stats.Voltage
	if volt != nil {
		// voltage field must be non zero to be considered supported
		if !utils.IsNonZeroValue(volt.Voltage) {
			ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_VOLTAGE.String())
		}
		if !utils.IsNonZeroValue(volt.GFXVoltage) {
			ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_GFX_VOLTAGE.String())
		}
		if !utils.IsNonZeroValue(volt.MemoryVoltage) {
			ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_MEMORY_VOLTAGE.String())
		}
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuVoltage, exportermetrics.GPUMetricField_GPU_VOLTAGE.String(),
			labels, volt.Voltage)
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuGFXVoltage, exportermetrics.GPUMetricField_GPU_GFX_VOLTAGE.String(),
			labels, volt.GFXVoltage)
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuMemVoltage, exportermetrics.GPUMetricField_GPU_MEMORY_VOLTAGE.String(),
			labels, volt.MemoryVoltage)
	}

	// pcie status
	pcieStatus := status.PCIeStatus
	if pcieStatus != nil {
		// partitioned gpu may not have pcie info, in that case all the pcie related metrics will be marked as unsupported and skipped
		if !utils.IsNonZeroValue(pcieStatus.Speed) {
			ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_PCIE_SPEED.String())
			ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_PCIE_MAX_SPEED.String())
			ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_PCIE_BANDWIDTH.String())
		}
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuPCIeSpeed, exportermetrics.GPUMetricField_PCIE_SPEED.String(),
			labels, pcieStatus.Speed)
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuPCIeMaxSpeed, exportermetrics.GPUMetricField_PCIE_MAX_SPEED.String(),
			labels, pcieStatus.MaxSpeed)
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuPCIeBandwidth, exportermetrics.GPUMetricField_PCIE_BANDWIDTH.String(),
			labels, pcieStatus.Bandwidth)
	}

	// pcie stats
	pcieStats := stats.PCIeStats
	if pcieStats != nil {
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuPCIeReplayCount, exportermetrics.GPUMetricField_PCIE_REPLAY_COUNT.String(),
			labels, pcieStats.ReplayCount)
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuPCIeRecoveryCount, exportermetrics.GPUMetricField_PCIE_RECOVERY_COUNT.String(),
			labels, pcieStats.RecoveryCount)
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuPCIeReplayRolloverCount, exportermetrics.GPUMetricField_PCIE_REPLAY_ROLLOVER_COUNT.String(),
			labels, pcieStats.ReplayRolloverCount)
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuPCIeNACKSentCount, exportermetrics.GPUMetricField_PCIE_NACK_SENT_COUNT.String(),
			labels, pcieStats.NACKSentCount)
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuPCIeNACKReceivedCount, exportermetrics.GPUMetricField_PCIE_NACK_RECEIVED_COUNT.String(),
			labels, pcieStats.NACKReceivedCount)
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuPcieRx, exportermetrics.GPUMetricField_PCIE_RX.String(),
			labels, pcieStats.RxBytes)
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuPcieTx, exportermetrics.GPUMetricField_PCIE_TX.String(),
			labels, pcieStats.TxBytes)
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuPcieBidirBandwidth, exportermetrics.GPUMetricField_PCIE_BIDIRECTIONAL_BANDWIDTH.String(),
			labels, pcieStats.BiDirBandwidth)
	}

	if !utils.IsNonZeroValue(stats.EnergyConsumed) {
		ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_ENERGY_CONSUMED.String())
	}
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEnergyConsumed, exportermetrics.GPUMetricField_GPU_ENERGY_CONSUMED.String(),
		labels, stats.EnergyConsumed)

	// clock status
	clockStatus := status.ClockStatus
	if clockStatus != nil {
		// no clock info available for partitioned gpu, no further filter is needed
		if len(clockStatus) == 0 {
			ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_CLOCK.String())
		}
		for j, clock := range clockStatus {
			labelsWithIndex["clock_index"] = fmt.Sprintf("%v", j)
			clockTypeNormalized := utils.NormalizeStringWithoutPrefix(clock.Type.String(), "GPU_CLOCK_TYPE_")
			labelsWithIndex["clock_type"] = clockTypeNormalized
			if utils.IsValueApplicable(clock.Frequency) {
				ga.metrics.gpuClock.With(labelsWithIndex).Set(float64(clock.Frequency))
			}
			if utils.IsValueApplicable(clock.LowFrequency) {
				ga.metrics.gpuMinClock.With(labelsWithIndex).Set(float64(clock.LowFrequency))
			}
			if utils.IsValueApplicable(clock.HighFrequency) {
				ga.metrics.gpuMaxClock.With(labelsWithIndex).Set(float64(clock.HighFrequency))
			}
		}
		delete(labelsWithIndex, "clock_index")
		delete(labelsWithIndex, "clock_type")
	} else {
		ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_CLOCK.String())
	}

	if !utils.IsNonZeroValue(stats.PowerUsage) {
		ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_POWER_USAGE.String())
	}
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuPowerUsage, exportermetrics.GPUMetricField_GPU_POWER_USAGE.String(), labels, stats.PowerUsage)

	vramMaxBW := status.GetVRAMStatus().GetMaxBandwidth()
	// 0 = not populated (Radeon, non-primary partitions), not a real bandwidth
	if !utils.IsNonZeroValue(vramMaxBW) {
		ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_VRAM_MAX_BANDWIDTH.String())
	}
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuVramMaxBandwidth, exportermetrics.GPUMetricField_GPU_VRAM_MAX_BANDWIDTH.String(), labels, float64(vramMaxBW))

	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccCorrectTotal, exportermetrics.GPUMetricField_GPU_ECC_CORRECT_TOTAL.String(),
		labels, stats.TotalCorrectableErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccUncorrectTotal, exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_TOTAL.String(),
		labels, stats.TotalUncorrectableErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccCorrectSDMA, exportermetrics.GPUMetricField_GPU_ECC_CORRECT_SDMA.String(),
		labels, stats.SDMACorrectableErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccUncorrectSDMA, exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_SDMA.String(),
		labels, stats.SDMAUncorrectableErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccCorrectGFX, exportermetrics.GPUMetricField_GPU_ECC_CORRECT_GFX.String(),
		labels, stats.GFXCorrectableErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccUncorrectGFX, exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_GFX.String(),
		labels, stats.GFXUncorrectableErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccCorrectMMHUB, exportermetrics.GPUMetricField_GPU_ECC_CORRECT_MMHUB.String(),
		labels, stats.MMHUBCorrectableErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccUncorrectMMHUB, exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_MMHUB.String(),
		labels, stats.MMHUBUncorrectableErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccCorrectATHUB, exportermetrics.GPUMetricField_GPU_ECC_CORRECT_ATHUB.String(),
		labels, stats.ATHUBCorrectableErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccUncorrectATHUB, exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_ATHUB.String(),
		labels, stats.ATHUBUncorrectableErrors)

	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccCorrectBIF, exportermetrics.GPUMetricField_GPU_ECC_CORRECT_BIF.String(),
		labels, stats.BIFCorrectableErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccUncorrectBIF, exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_BIF.String(),
		labels, stats.BIFUncorrectableErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccCorrectHDP, exportermetrics.GPUMetricField_GPU_ECC_CORRECT_HDP.String(),
		labels, stats.HDPCorrectableErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccUncorrectHDP, exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_HDP.String(),
		labels, stats.HDPUncorrectableErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccCorrectXgmiWAFL, exportermetrics.GPUMetricField_GPU_ECC_CORRECT_XGMI_WAFL.String(),
		labels, stats.XGMIWAFLCorrectableErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccUncorrectXgmiWAFL, exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_XGMI_WAFL.String(),
		labels, stats.XGMIWAFLUncorrectableErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccCorrectDF, exportermetrics.GPUMetricField_GPU_ECC_CORRECT_DF.String(),
		labels, stats.DFCorrectableErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccUncorrectDF, exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_DF.String(),
		labels, stats.DFUncorrectableErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccCorrectSMN, exportermetrics.GPUMetricField_GPU_ECC_CORRECT_SMN.String(),
		labels, stats.SMNCorrectableErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccUncorrectSMN, exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_SMN.String(),
		labels, stats.SMNUncorrectableErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccCorrectSEM, exportermetrics.GPUMetricField_GPU_ECC_CORRECT_SEM.String(),
		labels, stats.SEMCorrectableErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccUncorrectSEM, exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_SEM.String(),
		labels, stats.SEMUncorrectableErrors)

	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccCorrectMP0, exportermetrics.GPUMetricField_GPU_ECC_CORRECT_MP0.String(),
		labels, stats.MP0CorrectableErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccUncorrectMP0, exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_MP0.String(),
		labels, stats.MP0UncorrectableErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccCorrectMP1, exportermetrics.GPUMetricField_GPU_ECC_CORRECT_MP1.String(),
		labels, stats.MP1CorrectableErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccUncorrectMP1, exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_MP1.String(),
		labels, stats.MP1UncorrectableErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccCorrectFUSE, exportermetrics.GPUMetricField_GPU_ECC_CORRECT_FUSE.String(),
		labels, stats.FUSECorrectableErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccUncorrectFUSE, exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_FUSE.String(),
		labels, stats.FUSEUncorrectableErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccCorrectUMC, exportermetrics.GPUMetricField_GPU_ECC_CORRECT_UMC.String(),
		labels, stats.UMCCorrectableErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccUncorrectUMC, exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_UMC.String(),
		labels, stats.UMCUncorrectableErrors)

	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccCorrectMCA, exportermetrics.GPUMetricField_GPU_ECC_CORRECT_MCA.String(),
		labels, stats.MCACorrectableErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccUncorrectMCA, exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_MCA.String(),
		labels, stats.MCAUncorrectableErrors)

	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccCorrectVCN, exportermetrics.GPUMetricField_GPU_ECC_CORRECT_VCN.String(),
		labels, stats.VCNCorrectableErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccUncorrectVCN, exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_VCN.String(),
		labels, stats.VCNUncorrectableErrors)

	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccCorrectJPEG, exportermetrics.GPUMetricField_GPU_ECC_CORRECT_JPEG.String(),
		labels, stats.JPEGCorrectableErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccUncorrectJPEG, exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_JPEG.String(),
		labels, stats.JPEGUncorrectableErrors)

	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccCorrectIH, exportermetrics.GPUMetricField_GPU_ECC_CORRECT_IH.String(),
		labels, stats.IHCorrectableErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccUncorrectIH, exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_IH.String(),
		labels, stats.IHUncorrectableErrors)

	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccCorrectMPIO, exportermetrics.GPUMetricField_GPU_ECC_CORRECT_MPIO.String(),
		labels, stats.MPIOCorrectableErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccUncorrectMPIO, exportermetrics.GPUMetricField_GPU_ECC_UNCORRECT_MPIO.String(),
		labels, stats.MPIOUncorrectableErrors)

	// Deferred ECC Errors
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccDeferredTotal, exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_TOTAL.String(),
		labels, stats.TotalDeferredErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccDeferredSDMA, exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_SDMA.String(),
		labels, stats.SDMADeferredErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccDeferredGFX, exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_GFX.String(),
		labels, stats.GFXDeferredErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccDeferredMMHUB, exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_MMHUB.String(),
		labels, stats.MMHUBDeferredErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccDeferredATHUB, exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_ATHUB.String(),
		labels, stats.ATHUBDeferredErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccDeferredBIF, exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_BIF.String(),
		labels, stats.BIFDeferredErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccDeferredHDP, exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_HDP.String(),
		labels, stats.HDPDeferredErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccDeferredXgmiWAFL, exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_XGMI_WAFL.String(),
		labels, stats.XGMIWAFLDeferredErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccDeferredDF, exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_DF.String(),
		labels, stats.DFDeferredErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccDeferredSMN, exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_SMN.String(),
		labels, stats.SMNDeferredErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccDeferredSEM, exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_SEM.String(),
		labels, stats.SEMDeferredErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccDeferredMP0, exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_MP0.String(),
		labels, stats.MP0DeferredErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccDeferredMP1, exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_MP1.String(),
		labels, stats.MP1DeferredErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccDeferredFUSE, exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_FUSE.String(),
		labels, stats.FUSEDeferredErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccDeferredUMC, exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_UMC.String(),
		labels, stats.UMCDeferredErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccDeferredMCA, exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_MCA.String(),
		labels, stats.MCADeferredErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccDeferredVCN, exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_VCN.String(),
		labels, stats.VCNDeferredErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccDeferredJPEG, exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_JPEG.String(),
		labels, stats.JPEGDeferredErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccDeferredIH, exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_IH.String(),
		labels, stats.IHDeferredErrors)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuEccDeferredMPIO, exportermetrics.GPUMetricField_GPU_ECC_DEFERRED_MPIO.String(),
		labels, stats.MPIODeferredErrors)

	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.xgmiNbrNopTx0, exportermetrics.GPUMetricField_GPU_XGMI_NBR_0_NOP_TX.String(),
		labels, stats.XGMINeighbor0TxNOPs)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.xgmiNbrReqTx0, exportermetrics.GPUMetricField_GPU_XGMI_NBR_0_REQ_TX.String(),
		labels, stats.XGMINeighbor0TxRequests)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.xgmiNbrRespTx0, exportermetrics.GPUMetricField_GPU_XGMI_NBR_0_RESP_TX.String(),
		labels, stats.XGMINeighbor0TxResponses)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.xgmiNbrBeatsTx0, exportermetrics.GPUMetricField_GPU_XGMI_NBR_0_BEATS_TX.String(),
		labels, stats.XGMINeighbor0TXBeats)

	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.xgmiNbrNopTx1, exportermetrics.GPUMetricField_GPU_XGMI_NBR_1_NOP_TX.String(),
		labels, stats.XGMINeighbor1TxNOPs)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.xgmiNbrReqTx1, exportermetrics.GPUMetricField_GPU_XGMI_NBR_1_REQ_TX.String(),
		labels, stats.XGMINeighbor1TxRequests)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.xgmiNbrRespTx1, exportermetrics.GPUMetricField_GPU_XGMI_NBR_1_RESP_TX.String(),
		labels, stats.XGMINeighbor1TxResponses)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.xgmiNbrBeatsTx1, exportermetrics.GPUMetricField_GPU_XGMI_NBR_1_BEATS_TX.String(),
		labels, stats.XGMINeighbor1TXBeats)

	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.xgmiNbrTxTput0, exportermetrics.GPUMetricField_GPU_XGMI_NBR_0_TX_THRPUT.String(),
		labels, stats.XGMINeighbor0TxThroughput)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.xgmiNbrTxTput1, exportermetrics.GPUMetricField_GPU_XGMI_NBR_1_TX_THRPUT.String(),
		labels, stats.XGMINeighbor1TxThroughput)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.xgmiNbrTxTput2, exportermetrics.GPUMetricField_GPU_XGMI_NBR_2_TX_THRPUT.String(),
		labels, stats.XGMINeighbor2TxThroughput)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.xgmiNbrTxTput3, exportermetrics.GPUMetricField_GPU_XGMI_NBR_3_TX_THRPUT.String(),
		labels, stats.XGMINeighbor3TxThroughput)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.xgmiNbrTxTput4, exportermetrics.GPUMetricField_GPU_XGMI_NBR_4_TX_THRPUT.String(),
		labels, stats.XGMINeighbor4TxThroughput)
	ga.fl.logWithValidateAndExport(gpuid, ga.metrics.xgmiNbrTxTput5, exportermetrics.GPUMetricField_GPU_XGMI_NBR_5_TX_THRPUT.String(),
		labels, stats.XGMINeighbor5TxThroughput)

	vramUsage := stats.VRAMUsage
	vramStatus := status.GetVRAMStatus()
	var totalVRAM, usedVRAM, freeVRAM float64
	if vramUsage != nil {
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuTotalVisibleVram, exportermetrics.GPUMetricField_GPU_TOTAL_VISIBLE_VRAM.String(),
			labels, vramUsage.TotalVisibleVRAM)
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuUsedVisibleVram, exportermetrics.GPUMetricField_GPU_USED_VISIBLE_VRAM.String(),
			labels, vramUsage.UsedVisibleVRAM)
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuFreeVisibleVram, exportermetrics.GPUMetricField_GPU_FREE_VISIBLE_VRAM.String(),
			labels, vramUsage.FreeVisibleVRAM)

		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuTotalGTT, exportermetrics.GPUMetricField_GPU_TOTAL_GTT.String(),
			labels, vramUsage.TotalGTT)
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuUsedGTT, exportermetrics.GPUMetricField_GPU_USED_GTT.String(),
			labels, vramUsage.UsedGTT)
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuFreeGTT, exportermetrics.GPUMetricField_GPU_FREE_GTT.String(),
			labels, vramUsage.FreeGTT)
	}
	if vramStatus != nil {
		totalVRAM = utils.NormalizeUint64(vramStatus.Size)
	}
	// check raw value before NormalizeUint64 folds the NA sentinel to 0
	usedVRAMValid := vramUsage != nil && utils.IsValueApplicable(vramUsage.UsedVRAM)
	if usedVRAMValid {
		usedVRAM = utils.NormalizeUint64(vramUsage.UsedVRAM)
	}
	freeVRAM = totalVRAM - usedVRAM
	if totalVRAM != 0 {
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuTotalVram, exportermetrics.GPUMetricField_GPU_TOTAL_VRAM.String(), labels, totalVRAM)
		// suppress used and derived free together when used is the NA sentinel
		if usedVRAMValid {
			ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuUsedVram, exportermetrics.GPUMetricField_GPU_USED_VRAM.String(), labels, usedVRAM)
			ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuFreeVram, exportermetrics.GPUMetricField_GPU_FREE_VRAM.String(), labels, freeVRAM)
		}
	}
	xgmiStats := stats.XGMILinkStats
	if xgmiStats != nil {
		rxExported, txExported := false, false
		for j, linkStat := range xgmiStats {
			labelsWithIndex["link_index"] = fmt.Sprintf("%v", j)
			if utils.IsValueApplicable(linkStat.DataRead) {
				ga.metrics.gpuXgmiLinkStatsRx.With(labelsWithIndex).Set(float64(linkStat.DataRead))
				rxExported = true
			}
			if utils.IsValueApplicable(linkStat.DataWrite) {
				ga.metrics.gpuXgmiLinkStatsTx.With(labelsWithIndex).Set(float64(linkStat.DataWrite))
				txExported = true
			}
		}
		delete(labelsWithIndex, "link_index")
		if !rxExported {
			ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_XGMI_LINK_RX.String())
		}
		if !txExported {
			ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_XGMI_LINK_TX.String())
		}
	}
	violationStats := stats.ViolationStats
	if violationStats != nil {
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuCurrAccCtr, exportermetrics.GPUMetricField_GPU_VIOLATION_CURRENT_ACCUMULATED_COUNTER.String(),
			labels, violationStats.CurrentAccumulatedCounter)
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuProcHRA, exportermetrics.GPUMetricField_GPU_VIOLATION_PROCESSOR_HOT_RESIDENCY_ACCUMULATED.String(),
			labels, violationStats.ProcessorHotResidencyAccumulated)
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuPPTRA, exportermetrics.GPUMetricField_GPU_VIOLATION_PPT_RESIDENCY_ACCUMULATED.String(),
			labels, violationStats.PPTResidencyAccumulated)
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuSTRA, exportermetrics.GPUMetricField_GPU_VIOLATION_SOCKET_THERMAL_RESIDENCY_ACCUMULATED.String(),
			labels, violationStats.SocketThermalResidencyAccumulated)
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuVRTRA, exportermetrics.GPUMetricField_GPU_VIOLATION_VR_THERMAL_RESIDENCY_ACCUMULATED.String(),
			labels, violationStats.VRThermalResidencyAccumulated)
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuHBMTRA, exportermetrics.GPUMetricField_GPU_VIOLATION_HBM_THERMAL_RESIDENCY_ACCUMULATED.String(),
			labels, violationStats.HBMThermalResidencyAccumulated)
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuProcHRPercent, exportermetrics.GPUMetricField_GPU_VIOLATION_PROCESSOR_HOT_RESIDENCY_PERCENTAGE.String(),
			labels, violationStats.ProcessorHotResidencyPercentage)
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuPPTRPercent, exportermetrics.GPUMetricField_GPU_VIOLATION_PPT_RESIDENCY_PERCENTAGE.String(),
			labels, violationStats.PPTResidencyPercentage)
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuSTRPercent, exportermetrics.GPUMetricField_GPU_VIOLATION_SOCKET_THERMAL_RESIDENCY_PERCENTAGE.String(),
			labels, violationStats.SocketThermalResidencyPercentage)
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuVRTRPercent, exportermetrics.GPUMetricField_GPU_VIOLATION_VR_THERMAL_RESIDENCY_PERCENTAGE.String(),
			labels, violationStats.VRThermalResidencyPercentage)
		ga.fl.logWithValidateAndExport(gpuid, ga.metrics.gpuHBMTRPercent, exportermetrics.GPUMetricField_GPU_VIOLATION_HBM_THERMAL_RESIDENCY_PERCENTAGE.String(),
			labels, violationStats.HBMThermalResidencyPercentage)

		for xcc_index, powerAcc := range violationStats.GFXBelowHostLimitPowerAccumulated {
			labelsWithIndex["xcc_index"] = fmt.Sprintf("%v", xcc_index)
			if xcc_index == 0 && !utils.IsValueApplicable(powerAcc) {
				ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_VIOLATION_GFX_CLOCK_BELOW_HOST_LIMIT_POWER_ACCUMULATED.String())
				break
			} else if utils.IsValueApplicable(powerAcc) {
				ga.metrics.gpuGfxBelowHostLimitPowerAcc.With(labelsWithIndex).Set(float64(powerAcc))
			}
		}
		for xcc_index, thmAcc := range violationStats.GFXBelowHostLimitTHMAccumulated {
			labelsWithIndex["xcc_index"] = fmt.Sprintf("%v", xcc_index)
			if xcc_index == 0 && !utils.IsValueApplicable(thmAcc) {
				ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_VIOLATION_GFX_CLOCK_BELOW_HOST_LIMIT_THERMAL_ACCUMULATED.String())
				break
			} else if utils.IsValueApplicable(thmAcc) {
				ga.metrics.gpuGfxBelowHostLimitTHMAcc.With(labelsWithIndex).Set(float64(thmAcc))
			}
		}
		for xcc_index, lowUtilAcc := range violationStats.GFXLowUtilizationAccumulated {
			labelsWithIndex["xcc_index"] = fmt.Sprintf("%v", xcc_index)
			if xcc_index == 0 && !utils.IsValueApplicable(lowUtilAcc) {
				ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_VIOLATION_LOW_UTILIZATION_ACCUMULATED.String())
				break
			} else if utils.IsValueApplicable(lowUtilAcc) {
				ga.metrics.gpuGfxLowUtilizationAcc.With(labelsWithIndex).Set(float64(lowUtilAcc))
			}
		}
		for xcc_index, totAcc := range violationStats.GFXBelowHostLimitTotalAccumulated {
			labelsWithIndex["xcc_index"] = fmt.Sprintf("%v", xcc_index)
			if xcc_index == 0 && !utils.IsValueApplicable(totAcc) {
				ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_VIOLATION_GFX_CLOCK_BELOW_HOST_LIMIT_TOTAL_ACCUMULATED.String())
				break
			} else if utils.IsValueApplicable(totAcc) {
				ga.metrics.gpuGfxBelowHostLimitTotalAcc.With(labelsWithIndex).Set(float64(totAcc))
			}
		}
		for xcc_index, powerPer := range violationStats.GFXBelowHostLimitPowerPercentage {
			labelsWithIndex["xcc_index"] = fmt.Sprintf("%v", xcc_index)
			if xcc_index == 0 && !utils.IsValueApplicable(powerPer) {
				ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_VIOLATION_GFX_CLOCK_BELOW_HOST_LIMIT_POWER_PERCENTAGE.String())
				break
			} else if utils.IsValueApplicable(powerPer) {
				ga.metrics.gpuGfxBelowHostLimitPowerPercent.With(labelsWithIndex).Set(float64(powerPer))
			}
		}
		for xcc_index, thmPer := range violationStats.GFXBelowHostLimitTHMPercentage {
			labelsWithIndex["xcc_index"] = fmt.Sprintf("%v", xcc_index)
			if xcc_index == 0 && !utils.IsValueApplicable(thmPer) {
				ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_VIOLATION_GFX_CLOCK_BELOW_HOST_LIMIT_THERMAL_PERCENTAGE.String())
				break
			} else if utils.IsValueApplicable(thmPer) {
				ga.metrics.gpuGfxBelowHostLimitTHMPercent.With(labelsWithIndex).Set(float64(thmPer))
			}
		}
		for xcc_index, lowUtilPer := range violationStats.GFXLowUtilizationPercentage {
			labelsWithIndex["xcc_index"] = fmt.Sprintf("%v", xcc_index)
			if xcc_index == 0 && !utils.IsValueApplicable(lowUtilPer) {
				ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_VIOLATION_LOW_UTILIZATION_PERCENTAGE.String())
				break
			} else if utils.IsValueApplicable(lowUtilPer) {
				ga.metrics.gpuGfxLowUtilizationPercent.With(labelsWithIndex).Set(float64(lowUtilPer))
			}
		}
		for xcc_index, totPer := range violationStats.GFXBelowHostLimitTotalPercentage {
			labelsWithIndex["xcc_index"] = fmt.Sprintf("%v", xcc_index)
			if xcc_index == 0 && !utils.IsValueApplicable(totPer) {
				ga.fl.markUnsupportedFields(gpuid, exportermetrics.GPUMetricField_GPU_VIOLATION_GFX_CLOCK_BELOW_HOST_LIMIT_TOTAL_PERCENTAGE.String())
				break
			} else if utils.IsValueApplicable(totPer) {
				ga.metrics.gpuGfxBelowHostLimitTotalPercent.With(labelsWithIndex).Set(float64(totPer))
			}
		}
		// clean up
		delete(labelsWithIndex, "xcc_index")
	}

	// populate cper afid errors if available
	if len(cperEntryMap) > 0 {
		if c, ok := cperEntryMap[gpuuuid]; ok {
			normalizedValue := utils.NormalizeStringWithoutPrefix(c.Severity.String(), "CPER_SEVERITY_")
			labelsWithIndex["severity"] = normalizedValue
			for i, afid := range c.AFId {
				labelsWithIndex["afid_index"] = fmt.Sprintf("%v", i)
				ga.metrics.gpuAfidErrors.With(labelsWithIndex).Set(float64(afid))
			}
			delete(labelsWithIndex, "afid_index")
			delete(labelsWithIndex, "severity")
		}
	}

	processStatus := status.GetProcessStatus()
	if processStatus != nil && len(processStatus.GetProcessInfo()) != 0 {
		// populate process info metrics if available and valid
		for _, procInfo := range processStatus.GetProcessInfo() {
			pid := procInfo.GetPId()
			val := procInfo.GetCUOccupancy()
			if pid == 0 || !utils.IsValueApplicable(val) {
				continue
			}
			labelsWithIndex["process_id"] = fmt.Sprintf("%v", pid)
			ga.metrics.gpuProcessCuOcc.With(labelsWithIndex).Set(float64(val))
		}
		delete(labelsWithIndex, "process_id")
	}

	// populate prof metrics if available
	if profMetrics == nil {
		return
	}

	// Check if all enabled profiler fields are present in profMetrics
	for profileFieldName, enabled := range ga.exportFieldMap {
		if !enabled {
			continue
		}
		if meta, ok := ga.fieldMetricsMap[profileFieldName]; ok {
			if meta.Alias != "" {
				if _, exists := profMetrics[meta.Alias]; !exists {
					ga.fl.markUnsupportedFields(gpuid, profileFieldName)
				}
			}
		}
	}

	// map list entry to exporter fields rocprofilerclient/rocpclient.cpp
	// (all_fields)
	// case sensitive
	for mkey, value := range profMetrics {

		switch mkey {
		case "GRBM_GUI_ACTIVE":
			ga.metrics.gpuGrbmGuiActivity.With(labels).Set(value)
		case "SQ_WAVES":
			ga.metrics.gpuSqWaves.With(labels).Set(value)
		case "GRBM_COUNT":
			ga.metrics.gpuGrbmCount.With(labels).Set(value)
		case "GPU_UTIL":
			ga.metrics.gpuGPUUtil.With(labels).Set(utils.NormalizePercent(value))
		case "FETCH_SIZE":
			ga.metrics.gpuFetchSize.With(labels).Set(value)
		case "WRITE_SIZE":
			ga.metrics.gpuWriteSize.With(labels).Set(value)
		case "TOTAL_16_OPS":
			ga.metrics.gpuTotal16Ops.With(labels).Set(value)
		case "TOTAL_32_OPS":
			ga.metrics.gpuTotal32Ops.With(labels).Set(value)
		case "TOTAL_64_OPS":
			ga.metrics.gpuTotal64Ops.With(labels).Set(value)
		case "CPC_CPC_STAT_BUSY":
			ga.metrics.gpuCpcStatBusy.With(labels).Set(value)
		case "CPC_CPC_STAT_IDLE":
			ga.metrics.gpuCpcStatIdle.With(labels).Set(value)
		case "CPC_CPC_STAT_STALL":
			ga.metrics.gpuCpcStatStall.With(labels).Set(value)
		case "CPC_CPC_TCIU_BUSY":
			ga.metrics.gpuCpcTciuBusy.With(labels).Set(value)
		case "CPC_CPC_TCIU_IDLE":
			ga.metrics.gpuCpcTciuIdle.With(labels).Set(value)
		case "CPC_CPC_UTCL2IU_BUSY":
			ga.metrics.gpuCpcUtcl2iuBusy.With(labels).Set(value)
		case "CPC_CPC_UTCL2IU_IDLE":
			ga.metrics.gpuCpcUtcl2iuIdle.With(labels).Set(value)
		case "CPC_CPC_UTCL2IU_STALL":
			ga.metrics.gpuCpcUtcl2iuStall.With(labels).Set(value)
		case "CPC_ME1_BUSY_FOR_PACKET_DECODE":
			ga.metrics.gpuCpcME1BusyForPacketDecode.With(labels).Set(value)
		case "CPC_ME1_DC0_SPI_BUSY":
			ga.metrics.gpuCpcME1Dc0SpiBusy.With(labels).Set(value)
		case "CPC_UTCL1_STALL_ON_TRANSLATION":
			ga.metrics.gpuCpcUtcl1StallOnTranslation.With(labels).Set(value)
		case "CPC_ALWAYS_COUNT":
			ga.metrics.gpuCpcAlwaysCount.With(labels).Set(value)
		case "CPC_ADC_VALID_CHUNK_NOT_AVAIL":
			ga.metrics.gpuCpcAdcValidChunkNotAvail.With(labels).Set(value)
		case "CPC_ADC_DISPATCH_ALLOC_DONE":
			ga.metrics.gpuCpcAdcDispatchAllocDone.With(labels).Set(value)
		case "CPC_ADC_VALID_CHUNK_END":
			ga.metrics.gpuCpcAdcValidChunkEnd.With(labels).Set(value)
		case "CPC_SYNC_FIFO_FULL_LEVEL":
			ga.metrics.gpuCpcSynFifoFullLevel.With(labels).Set(value)
		case "CPC_SYNC_FIFO_FULL":
			ga.metrics.gpuCpcSynFifoFull.With(labels).Set(value)
		case "CPC_GD_BUSY":
			ga.metrics.gpuCpcGdBusy.With(labels).Set(value)
		case "CPC_TG_SEND":
			ga.metrics.gpuCpcTgSend.With(labels).Set(value)
		case "CPC_WALK_NEXT_CHUNK":
			ga.metrics.gpuCpcWalkNextChunk.With(labels).Set(value)
		case "CPC_STALLED_BY_SE0_SPI":
			ga.metrics.gpuCpcStalledBySe0Spi.With(labels).Set(value)
		case "CPC_STALLED_BY_SE1_SPI":
			ga.metrics.gpuCpcStalledBySe1Spi.With(labels).Set(value)
		case "CPC_STALLED_BY_SE2_SPI":
			ga.metrics.gpuCpcStalledBySe2Spi.With(labels).Set(value)
		case "CPC_STALLED_BY_SE3_SPI":
			ga.metrics.gpuCpcStalledBySe3Spi.With(labels).Set(value)
		case "CPC_LTE_ALL":
			ga.metrics.gpuCpcLteAll.With(labels).Set(value)
		case "CPC_SYNC_WRREQ_FIFO_BUSY":
			ga.metrics.gpuCpcSyncWrreqFifoBusy.With(labels).Set(value)
		case "CPC_CANE_BUSY":
			ga.metrics.gpuCpcCaneBusy.With(labels).Set(value)
		case "CPC_CANE_STALL":
			ga.metrics.gpuCpcCaneStall.With(labels).Set(value)
		case "CPF_CMP_UTCL1_STALL_ON_TRANSLATION":
			ga.metrics.gpuCpfCmpUtcl1StallOnTrnsalation.With(labels).Set(value)
		case "CPF_CPF_STAT_BUSY":
			ga.metrics.gpuCpfStatBusy.With(labels).Set(value)
		case "CPF_CPF_STAT_IDLE":
			ga.metrics.gpuCpfStatIdle.With(labels).Set(value)
		case "CPF_CPF_STAT_STALL":
			ga.metrics.gpuCpfStatStall.With(labels).Set(value)
		case "CPF_CPF_TCIU_BUSY":
			ga.metrics.gpuCpfStatTciuBusy.With(labels).Set(value)
		case "CPF_CPF_TCIU_IDLE":
			ga.metrics.gpuCpfStatTciuIdle.With(labels).Set(value)
		case "CPF_CPF_TCIU_STALL":
			ga.metrics.gpuCpfStatTciuStall.With(labels).Set(value)
		case "OccupancyPercent":
			ga.metrics.gpuOccPercent.With(labels).Set(utils.NormalizePercent(value))
		case "MfmaUtil":
			ga.metrics.gpuTensorActivePercent.With(labels).Set(utils.NormalizePercent(value))
		case "ValuPipeIssueUtil":
			ga.metrics.gpuValuPipeIssueUtil.With(labels).Set(utils.NormalizePercent(value))
		case "VALUBusy":
			ga.metrics.gpuSMActive.With(labels).Set(utils.NormalizePercent(value))
		case "MeanOccupancyPerActiveCU":
			ga.metrics.gpuOccPerActiveCU.With(labels).Set(value)
		case "MeanOccupancyPerCU":
			ga.metrics.gpuMeanOccPerCU.With(labels).Set(value)
		case "SIMD_UTILIZATION":
			ga.metrics.gpuSimdActive.With(labels).Set(utils.NormalizeFraction(value))
		}
	}

	// GPU_PROF_OCCUPANCY_ELAPSED = MeanOccupancyPerActiveCU / GRBM_GUI_ACTIVE
	// Mirrors the RDC rdc_rocp calculation: occupancy_val / active_cycles_val.
	// Only set when GRBM_GUI_ACTIVE is non-zero to avoid division by zero.
	grbmActive, hasActive := profMetrics["GRBM_GUI_ACTIVE"]
	occPerActiveCU, hasOcc := profMetrics["MeanOccupancyPerActiveCU"]
	if hasActive && hasOcc && grbmActive != 0 {
		ga.metrics.gpuOccElapsed.With(labels).Set(occPerActiveCU / grbmActive)
	}
}

func GetGPUMandatoryLabels() []string {
	return gpuMandatoryLables
}
