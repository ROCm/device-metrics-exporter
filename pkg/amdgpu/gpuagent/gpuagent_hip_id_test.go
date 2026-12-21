/*
Copyright (c) Advanced Micro Devices, Inc. All rights reserved.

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

package gpuagent

import (
	"fmt"
	"testing"

	"gotest.tools/assert"

	"github.com/ROCm/device-metrics-exporter/pkg/amdgpu/fsysdevice"
	amdgpu "github.com/ROCm/device-metrics-exporter/pkg/amdgpu/gen/amdgpu"
	"github.com/ROCm/device-metrics-exporter/pkg/exporter/gen/exportermetrics"
	"github.com/ROCm/device-metrics-exporter/pkg/exporter/logger"
)

const hipIDKey = "hip_id"

func hipIDGPU(index, nodeID uint32, bdf string) *amdgpu.GPU {
	return &amdgpu.GPU{
		Spec: &amdgpu.GPUSpec{Id: []byte(bdf)},
		Status: &amdgpu.GPUStatus{
			Index:      index,
			NodeId:     nodeID,
			PCIeStatus: &amdgpu.GPUPCIeStatus{PCIeBusId: bdf},
		},
	}
}

func hipIDClient(gpus []*amdgpu.GPU, labels ...string) *GPUAgentGPUClient {
	ga := &GPUAgentGPUClient{
		gpuIDMap:          make(map[string]GPUIDMeta),
		fsysDeviceHandler: &fsysdevice.FsysDevice{},
	}
	ga.initLabelConfigs(&exportermetrics.GPUMetricConfig{Labels: labels})
	ga.initGPUMetadata(gpus)
	return ga
}

// MI355X: KFD nodes 0-1 are the CPU sockets and GPU_ID follows PCI bus order,
// so ROCm device 0 (HIP_ID 0, KFD node 2, bus 75) is GPU_ID 3.
func TestHIPIDLabelFollowsKFDOrder(t *testing.T) {
	logger.Init(true)
	buses := []string{"05", "15", "65", "75", "85", "95", "e5", "f5"}
	wantHIPID := []uint32{1, 3, 2, 0, 5, 7, 6, 4} // amd-smi list -e, by GPU_ID
	var gpus []*amdgpu.GPU
	for i, hipID := range wantHIPID {
		gpus = append(gpus, hipIDGPU(uint32(i), 2+hipID, fmt.Sprintf("0000:%s:00.0", buses[i])))
	}

	ga := hipIDClient(gpus)
	_, ok := ga.populateLabelsFromGPU(nil, gpus[0], nil)[hipIDKey]
	assert.Assert(t, !ok, "hip_id must be off by default")

	ga = hipIDClient(gpus, "hip_id")
	for i, gpu := range gpus {
		labels := ga.populateLabelsFromGPU(nil, gpu, nil)
		assert.Equal(t, labels["gpu_id"], fmt.Sprintf("%v", i))
		assert.Equal(t, labels[hipIDKey], fmt.Sprintf("%v", wantHIPID[i]))
	}
}

func TestHIPIDLabelUnknownNodeID(t *testing.T) {
	logger.Init(true)
	// NodeId 0 (no KFD node, e.g. a hypervisor host) neither gets a HIP_ID nor
	// shifts the others
	known := hipIDGPU(0, 3, "0000:05:00.0")
	noKFD := hipIDGPU(1, 0, "0000:15:00.0")
	ga := hipIDClient([]*amdgpu.GPU{known, noKFD}, "HIP_ID")

	assert.Equal(t, ga.populateLabelsFromGPU(nil, known, nil)[hipIDKey], "0")
	assert.Equal(t, ga.populateLabelsFromGPU(nil, noKFD, nil)[hipIDKey], "NA")
	notInMetadata := hipIDGPU(2, 4, "0000:65:00.0")
	assert.Equal(t, ga.populateLabelsFromGPU(nil, notInMetadata, nil)[hipIDKey], "NA")
}

func TestHIPIDLabelPerPartition(t *testing.T) {
	logger.Init(true)
	// each partition is its own KFD node and HIP device, so unlike the
	// physical-GPU labels it does not take the parent's value
	var gpus []*amdgpu.GPU
	for p := uint32(0); p < 4; p++ {
		gpu := hipIDGPU(p, 2+p, fmt.Sprintf("0000:05:00.%d", p))
		gpu.Status.PartitionId = p
		gpus = append(gpus, gpu)
	}
	partitionMap := map[string]*amdgpu.GPU{"0000:05:00": gpus[0]}
	ga := hipIDClient(gpus, "HIP_ID")

	for p, gpu := range gpus {
		assert.Equal(t, ga.populateLabelsFromGPU(nil, gpu, partitionMap)[hipIDKey], fmt.Sprintf("%v", p))
	}
}
