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
	"encoding/json"
	"fmt"
	"math"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"gotest.tools/assert"

	amdgpu "github.com/ROCm/device-metrics-exporter/pkg/amdgpu/gen/amdgpu"
	"github.com/ROCm/device-metrics-exporter/pkg/exporter/gen/exportermetrics"
	"github.com/ROCm/device-metrics-exporter/pkg/exporter/logger"
)

const hipIDKey = "hip_id"

func hipIDGPU(index, hipID uint32, bdf string) *amdgpu.GPU {
	return &amdgpu.GPU{
		Spec: &amdgpu.GPUSpec{Id: []byte(bdf)},
		Status: &amdgpu.GPUStatus{
			Index:      index,
			HIPId:      proto.Uint32(hipID),
			PCIeStatus: &amdgpu.GPUPCIeStatus{PCIeBusId: bdf},
		},
	}
}

func hipIDClient(labels ...string) *GPUAgentGPUClient {
	ga := &GPUAgentGPUClient{}
	ga.initLabelConfigs(&exportermetrics.GPUMetricConfig{Labels: labels})
	return ga
}

// MI355X: GPU_ID follows PCI bus order and HIP_ID follows KFD node order, so
// ROCm device 0 (bus 75) is GPU_ID 3.
func TestHIPIDLabel(t *testing.T) {
	logger.Init(true)
	buses := []string{"05", "15", "65", "75", "85", "95", "e5", "f5"}
	hipIDs := []uint32{1, 3, 2, 0, 5, 7, 6, 4} // amd-smi list -e, by GPU_ID
	var gpus []*amdgpu.GPU
	for i, hipID := range hipIDs {
		gpus = append(gpus, hipIDGPU(uint32(i), hipID, fmt.Sprintf("0000:%s:00.0", buses[i])))
	}

	_, ok := hipIDClient().populateLabelsFromGPU(nil, gpus[0], nil)[hipIDKey]
	assert.Assert(t, !ok, "hip_id must be off by default")

	ga := hipIDClient("hip_id")
	for i, gpu := range gpus {
		labels := ga.populateLabelsFromGPU(nil, gpu, nil)
		assert.Equal(t, labels["gpu_id"], fmt.Sprintf("%v", i))
		assert.Equal(t, labels[hipIDKey], fmt.Sprintf("%v", hipIDs[i]))
	}
}

func TestHIPIDLabelNotAvailable(t *testing.T) {
	logger.Init(true)
	// gpuagent reports 0xFFFFFFFF when amdsmi has no HIP id (e.g. no KFD)
	gpu := hipIDGPU(0, math.MaxUint32, "0000:05:00.0")
	assert.Equal(t, hipIDClient("HIP_ID").populateLabelsFromGPU(nil, gpu, nil)[hipIDKey], "NA")
}

// a gpuagent without HIPId sends no field 32, which must read as NA rather than
// HIP id 0, while a reported HIP id 0 stays 0
func TestHIPIDLabelPresence(t *testing.T) {
	logger.Init(true)
	// GPUStatus{Index: 3} as serialized by a gpuagent without HIPId
	legacy := protowire.AppendVarint(protowire.AppendTag(nil, 1, protowire.VarintType), 3)
	hipIDZero := protowire.AppendVarint(protowire.AppendTag(legacy, 32, protowire.VarintType), 0)

	ga := hipIDClient("HIP_ID")
	for _, tc := range []struct {
		name    string
		payload []byte
		want    string
	}{
		{"field 32 absent", legacy, "NA"},
		{"field 32 is 0", hipIDZero, "0"},
	} {
		status := &amdgpu.GPUStatus{}
		assert.NilError(t, proto.Unmarshal(tc.payload, status), tc.name)
		gpu := &amdgpu.GPU{Spec: &amdgpu.GPUSpec{Id: []byte("0000:75:00.0")}, Status: status}
		assert.Equal(t, ga.populateLabelsFromGPU(nil, gpu, nil)[hipIDKey], tc.want, tc.name)
	}
}

// /gpumetrics encodes GPUGetResponse with encoding/json and amd-gpu-health
// decodes it the same way, so HIPId and its presence must survive that round trip
func TestHIPIDJSONRoundTrip(t *testing.T) {
	for _, hipID := range []*uint32{nil, proto.Uint32(0), proto.Uint32(5)} {
		data, err := json.Marshal(&amdgpu.GPUGetResponse{
			Response: []*amdgpu.GPU{{Status: &amdgpu.GPUStatus{HIPId: hipID}}},
		})
		assert.NilError(t, err)
		var resp amdgpu.GPUGetResponse
		assert.NilError(t, json.Unmarshal(data, &resp), string(data))
		assert.DeepEqual(t, resp.Response[0].GetStatus().HIPId, hipID)
	}
}

func TestHIPIDLabelPerPartition(t *testing.T) {
	logger.Init(true)
	// each partition is its own HIP device, so unlike the physical-GPU labels
	// it does not take the parent's value
	var gpus []*amdgpu.GPU
	for p := uint32(0); p < 4; p++ {
		gpu := hipIDGPU(p, 4+p, fmt.Sprintf("0000:05:00.%d", p))
		gpu.Status.PartitionId = p
		gpus = append(gpus, gpu)
	}
	partitionMap := map[string]*amdgpu.GPU{"0000:05:00": gpus[0]}
	ga := hipIDClient("HIP_ID")
	for p, gpu := range gpus {
		assert.Equal(t, ga.populateLabelsFromGPU(nil, gpu, partitionMap)[hipIDKey], fmt.Sprintf("%v", 4+p))
	}
}
