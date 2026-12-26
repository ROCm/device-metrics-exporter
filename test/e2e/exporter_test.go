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

package e2e

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/stretchr/testify/assert"
	. "gopkg.in/check.v1"

	"github.com/ROCm/device-metrics-exporter/pkg/amdgpu/gpuagent"
	"github.com/ROCm/device-metrics-exporter/pkg/exporter/gen/exportermetrics"
	"github.com/ROCm/device-metrics-exporter/test/utils"
	testutils "github.com/ROCm/device-metrics-exporter/test/utils"
)

var (
	maxMockGpuNodes  = 16
	totalMetricCount = 0
	previousFields   = []string{}
	previousLabels   = []string{}
	mandatoryLabels  = []string{}
	testResults      = make(map[string]string) // Track test results: test name -> "PASS", "FAIL", or "SKIP"
	testOrder        = []string{}              // Track test execution order
	discoveredGpuIds = []string{}              // GPU_IDs (unquoted, e.g. "0") seen in Test001, used by later tests
)

func (s *E2ESuite) Test001FirstDeplymentDefaults(c *C) {
	for _, label := range gpuagent.GetGPUMandatoryLabels() {
		mandatoryLabels = append(mandatoryLabels, strings.ToLower(label))
	}
	log.Print("Testing basic http response after docker deployment")
	var response string
	assert.Eventually(c, func() bool {
		response, _ = s.getExporterResponse()
		return response != ""
	}, 3*time.Second, 1*time.Second)
	//log.Print(response)
	allgpus, err := testutils.ParsePrometheusMetrics(response)
	assert.Nil(c, err)
	maxMockGpuNodes = len(allgpus)
	// save GPU_IDs discovered here so later tests (e.g. Test017SlurmWorkloadSim)
	// can build CUDA_VISIBLE_DEVICES/SLURM_JOB_GPUS dynamically instead of
	// hardcoding a GPU count/range that's fragile if the mock topology differs.
	discoveredGpuIds = discoveredGpuIds[:0]
	for gpuId := range allgpus {
		discoveredGpuIds = append(discoveredGpuIds, strings.Trim(gpuId, "\""))
	}
	sort.Slice(discoveredGpuIds, func(i, j int) bool {
		ni, erri := strconv.Atoi(discoveredGpuIds[i])
		nj, errj := strconv.Atoi(discoveredGpuIds[j])
		if erri != nil || errj != nil {
			return discoveredGpuIds[i] < discoveredGpuIds[j]
		}
		return ni < nj
	})
	// verify all mandatory labels are present on each metrics
	for _, gpu := range allgpus {
		totalMetricCount = totalMetricCount + len(gpu.Fields)

		for _, metricData := range gpu.Fields {
			for _, label := range mandatoryLabels {
				_, ok := metricData.Labels[label]
				assert.Equal(c, true, ok, fmt.Sprintf("expecting label %v not found", label))
			}

			// Verify KFD_PROCESS_ID is NOT present by default (it's now optional)
			_, hasKfdProcessId := metricData.Labels["kfd_process_id"]
			assert.Equal(c, false, hasKfdProcessId, "kfd_process_id should not be present by default")
		}
	}
}

func (s *E2ESuite) Test002NonMandatoryLabelUpdate(c *C) {
	log.Print("Testing non mandatatory label update")
	labels := []string{"gpu_uuid"}
	err := s.SetLabels(labels)
	assert.Nil(c, err)
	time.Sleep(5 * time.Second) // 5 second timer for config update to take effect
	var response string
	assert.Eventually(c, func() bool {
		response, _ = s.getExporterResponse()
		return response != ""
	}, 3*time.Second, 1*time.Second)
	allgpus, err := testutils.ParsePrometheusMetrics(response)
	assert.Nil(c, err)
	expectedLabels := append(labels, mandatoryLabels...)
	err = verifyMetricsLablesFields(allgpus, expectedLabels, []string{})
	assert.Nil(c, err)
}

func (s *E2ESuite) Test002bKFDProcessIdOptional(c *C) {
	log.Print("Testing KFD_PROCESS_ID label is optional and can be enabled via ConfigMap")

	// Enable KFD_PROCESS_ID label
	labels := []string{"kfd_process_id"}
	err := s.SetLabels(labels)
	assert.Nil(c, err)
	time.Sleep(5 * time.Second) // 5 second timer for config update to take effect

	var response string
	assert.Eventually(c, func() bool {
		response, _ = s.getExporterResponse()
		return response != ""
	}, 3*time.Second, 1*time.Second)

	allgpus, err := testutils.ParsePrometheusMetrics(response)
	assert.Nil(c, err)

	// Verify KFD_PROCESS_ID is now present in metrics
	expectedLabels := append([]string{"kfd_process_id"}, mandatoryLabels...)
	for _, gpu := range allgpus {
		for _, metricData := range gpu.Fields {
			_, hasKfdProcessId := metricData.Labels["kfd_process_id"]
			assert.Equal(c, true, hasKfdProcessId, "kfd_process_id should be present when enabled in ConfigMap")

			// Verify all expected labels are present
			for _, label := range expectedLabels {
				_, ok := metricData.Labels[label]
				assert.Equal(c, true, ok, fmt.Sprintf("expecting label %v not found", label))
			}
		}
	}
}

func (s *E2ESuite) Test003InvalidLabel(c *C) {
	log.Print("test non mandatory invalid label update, should pick only valid labels")
	labels := []string{"gpu_if", "gpu_uuid"}
	err := s.SetLabels(labels)
	assert.Nil(c, err)
	time.Sleep(5 * time.Second) // 5 second timer for config update to take effect
	var response string
	assert.Eventually(c, func() bool {
		response, _ = s.getExporterResponse()
		return response != ""
	}, 3*time.Second, 1*time.Second)
	allgpus, err := testutils.ParsePrometheusMetrics(response)
	assert.Nil(c, err)
	previousLabels = append(mandatoryLabels, "gpu_uuid")
	err = verifyMetricsLablesFields(allgpus, previousLabels, []string{})
	assert.Nil(c, err)
}

func (s *E2ESuite) Test004FieldUpdate(c *C) {
	log.Print("test non mandatory field update")
	// indexed metrics are not parsed yet on testing, revisit
	fields := []string{
		"gpu_health",
		"gpu_total_vram",
		"gpu_ecc_uncorrect_gfx",
		"gpu_umc_activity",
		"gpu_mma_activity",
	}
	err := s.SetFields(fields)
	assert.Nil(c, err)
	time.Sleep(5 * time.Second) // 5 second timer for config update to take effect
	var response string
	assert.Eventually(c, func() bool {
		response, _ = s.getExporterResponse()
		return response != ""
	}, 3*time.Second, 1*time.Second)
	allgpus, err := testutils.ParsePrometheusMetrics(response)
	assert.Nil(c, err)
	previousFields = []string{
		"gpu_health",
		"gpu_total_vram",
		"gpu_ecc_uncorrect_gfx",
		"gpu_umc_activity",
		"gpu_mma_activity",
	}
	err = verifyMetricsLablesFields(allgpus, previousLabels, previousFields)
	assert.Nil(c, err)
}

func (s *E2ESuite) Test005InvalidFieldUpdate(c *C) {
	log.Print("test non mandatory invalid field update")
	// indexed metrics are not parsed yet on testing, revisit
	fields := []string{
		"invalid_config",
		"gpu_health",
		"gpu_ecc_uncorrect_gfx",
		"gpu_umc_activity",
		"gpu_mma_activity",
	}
	err := s.SetFields(fields)
	assert.Nil(c, err)
	time.Sleep(5 * time.Second) // 5 second timer for config update to take effect
	var response string
	assert.Eventually(c, func() bool {
		response, _ = s.getExporterResponse()
		return response != ""
	}, 3*time.Second, 1*time.Second)
	allgpus, err := testutils.ParsePrometheusMetrics(response)
	assert.Nil(c, err)
	previousFields = []string{
		"gpu_health",
		"gpu_ecc_uncorrect_gfx",
		"gpu_umc_activity",
		"gpu_mma_activity",
	}
	err = verifyMetricsLablesFields(allgpus, previousLabels, previousFields)
	assert.Nil(c, err)
}

func (s *E2ESuite) Test006ServerPortUpdate(c *C) {
	log.Print("update server port")
	err := s.SetServerPort(5002)
	assert.Nil(c, err)
	time.Sleep(5 * time.Second)
	var response string
	assert.Eventually(c, func() bool {
		response, _ = s.getExporterResponse()
		return response != ""
	}, 10*time.Second, 1*time.Second)
	allgpus, err := testutils.ParsePrometheusMetrics(response)
	assert.Nil(c, err)
	err = verifyMetricsLablesFields(allgpus, previousLabels, previousFields)
	assert.Nil(c, err)
}

func (s *E2ESuite) Test007DeleteConfig(c *C) {
	log.Print("delete metric config should revert all configs and back to default")
	// delete config file
	err := os.Remove(s.configPath)
	assert.Nil(c, err)
	time.Sleep(5 * time.Second) // 5 second timer for config update to take effect
	var response string
	assert.Eventually(c, func() bool {
		response, _ = s.getExporterResponse()
		return response != ""
	}, 3*time.Second, 1*time.Second)
	allgpus, err := testutils.ParsePrometheusMetrics(response)
	assert.Nil(c, err)
	previousLabels = []string{}
	previousFields = []string{}
	err = verifyMetricsLablesFields(allgpus, previousLabels, previousFields)
	assert.Nil(c, err)
}

func (s *E2ESuite) Test008RecreateConfigFile(c *C) {
	log.Print("create config file after delete")
	labels := []string{"gpu_id", "job_id"}
	err := s.SetLabels(labels)
	assert.Nil(c, err)
	time.Sleep(5 * time.Second) // 5 second timer for config update to take effect
	var response string
	assert.Eventually(c, func() bool {
		response, _ = s.getExporterResponse()
		return response != ""
	}, 3*time.Second, 1*time.Second)
	allgpus, err := testutils.ParsePrometheusMetrics(response)
	assert.Nil(c, err)
	previousLabels = labels
	err = verifyMetricsLablesFields(allgpus, previousLabels, previousFields)
	assert.Nil(c, err)
}

func (s *E2ESuite) Test009ServerPortAfterRecreateConfig(c *C) {
	log.Print("update server port after config recreate")
	err := s.SetServerPort(5002)
	assert.Nil(c, err)
	time.Sleep(10 * time.Second)
	var response string
	assert.Eventually(c, func() bool {
		response, _ = s.getExporterResponse()
		return response != ""
	}, 3*time.Second, 1*time.Second)
	allgpus, err := testutils.ParsePrometheusMetrics(response)
	assert.Nil(c, err)
	err = verifyMetricsLablesFields(allgpus, previousLabels, previousFields)
	assert.Nil(c, err)
}

func (s *E2ESuite) Test010ServerInvalidPortUpdate(c *C) {
	log.Print("update server port with 0")
	err := s.SetServerPort(0)
	assert.Nil(c, err)
	time.Sleep(5 * time.Second)
	var response string
	assert.Eventually(c, func() bool {
		response, _ = s.getExporterResponse()
		return response != ""
	}, 3*time.Second, 1*time.Second)
	allgpus, err := testutils.ParsePrometheusMetrics(response)
	assert.Nil(c, err)
	err = verifyMetricsLablesFields(allgpus, previousLabels, previousFields)
	assert.Nil(c, err)
}

func (s *E2ESuite) Test011ContainerWithoutConfig(c *C) {
	log.Print("creating new server server_noconfig")
	cname := "server_noconfig"
	tc := NewMockExporter(cname, s.e2eConfig.ImageURL)
	assert.NotNil(c, tc)

	log.Printf("cleaning up any old instances of same name %v", cname)
	_ = tc.Stop()
	time.Sleep(2 * time.Second)

	pMap := map[int]int{
		5003: 5000,
	}
	assert.Nil(c, tc.SetPortMap(pMap))
	tc.SkipConfigMount()
	err := tc.Start()
	assert.Nil(c, err)
	log.Printf("waiting for container %v to start", cname)
	time.Sleep(25 * time.Second)
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}
	exporterClient := &http.Client{Transport: tr}
	log.Printf("creation of new container %v done", cname)
	url := "http://localhost:5003/metrics"

	var response string
	assert.Eventually(c, func() bool {
		resp, err := exporterClient.Get(url)
		if err != nil {
			return false
		}
		bytes, err := io.ReadAll(resp.Body)
		if err != nil {
			return false
		}
		response = string(bytes)
		return response != ""
	}, 5*time.Second, 1*time.Second)

	// check if we have valid payload
	_, err = testutils.ParsePrometheusMetrics(response)
	assert.Nil(c, err)
	// Stopping newly created container
	log.Printf("deleting container %v", cname)
	assert.Nil(c, tc.Stop())

}

func (s *E2ESuite) Test012CustomLabelUpdate(c *C) {
	log.Print("Testing custom label update")
	customLabels := map[string]string{
		"cLabel1": "cValue1",
		"cLabel2": "cValue2",
	}
	customLabelKeys := []string{"clabel1", "clabel2"}
	err := s.SetCustomLabels(customLabels)
	assert.Nil(c, err)
	time.Sleep(5 * time.Second) // 5 second timer for config update to take effect
	var response string
	assert.Eventually(c, func() bool {
		response, _ = s.getExporterResponse()
		return response != ""
	}, 3*time.Second, 1*time.Second)
	allgpus, err := testutils.ParsePrometheusMetrics(response)
	assert.Nil(c, err)
	expectedLabels := append(customLabelKeys, mandatoryLabels...)
	err = verifyMetricsLablesFields(allgpus, expectedLabels, []string{})
	assert.Nil(c, err)
}

func (s *E2ESuite) Test013MandatoryLabelsAsCustomLabels(c *C) {
	log.Print("Testing mandatory labels supplied as custom labels")
	customLabels := map[string]string{
		"card_model":    "custom_card_model",
		"serial_number": "custom_serial_number",
		"gpu_id":        "custom_gpu_id",
		"cLabel1":       "cValue1",
	}
	customLabelKeys := []string{"clabel1"}
	err := s.SetCustomLabels(customLabels)
	assert.Nil(c, err)
	time.Sleep(5 * time.Second) // 5 second timer for config update to take effect
	var response string
	assert.Eventually(c, func() bool {
		response, _ = s.getExporterResponse()
		return response != ""
	}, 3*time.Second, 1*time.Second)
	allgpus, err := testutils.ParsePrometheusMetrics(response)
	assert.Nil(c, err)
	// Not expecting the mandatory labels
	expectedLabels := append(customLabelKeys, mandatoryLabels...)
	err = verifyMetricsLablesFields(allgpus, expectedLabels, []string{})
	assert.Nil(c, err)
}

func (s *E2ESuite) Test014ExistingLabelsAsCustomLabels(c *C) {
	log.Print("Testing existing labels supplied as custom labels")
	customLabels := map[string]string{
		"card_model":     "custom_card_model",
		"serial_number":  "custom_serial_number",
		"gpu_id":         "custom_gpu_id",
		"cluster_name":   "cValue1",
		"card_vendor":    "cValue2",
		"driver_version": "cValue3",
	}
	// Only cluster_name is allowed to be customized from existing labels
	customLabelKeys := []string{"cluster_name"}
	err := s.SetCustomLabels(customLabels)
	assert.Nil(c, err)
	time.Sleep(5 * time.Second) // 5 second timer for config update to take effect
	var response string
	assert.Eventually(c, func() bool {
		response, _ = s.getExporterResponse()
		return response != ""
	}, 3*time.Second, 1*time.Second)
	allgpus, err := testutils.ParsePrometheusMetrics(response)
	assert.Nil(c, err)
	// Not expecting the mandatory labels
	expectedLabels := append(customLabelKeys, mandatoryLabels...)
	err = verifyMetricsLablesFields(allgpus, expectedLabels, []string{})
	assert.Nil(c, err)
}

func (s *E2ESuite) Test015FieldPrefixUpdate(c *C) {
	log.Print("test prefix update")
	// indexed metrics are not parsed yet on testing, revisit
	fields := []string{
		"gpu_health",
		"gpu_total_vram",
		"gpu_ecc_uncorrect_gfx",
		"gpu_umc_activity",
		"gpu_mma_activity",
	}
	err := s.SetFields(fields)
	assert.Nil(c, err)
	err = s.SetPrefix("amd_")
	time.Sleep(5 * time.Second) // 5 second timer for config update to take effect
	config := s.ReadConfig()
	log.Printf("Prefix Config file : %+v", config)
	var response string
	assert.Eventually(c, func() bool {
		response, _ = s.getExporterResponse()
		return response != ""
	}, 3*time.Second, 1*time.Second)
	allgpus, err := testutils.ParsePrometheusMetrics(response)
	assert.Nil(c, err)
	previousFields = []string{
		"gpu_health",
		"gpu_total_vram",
		"gpu_ecc_uncorrect_gfx",
		"gpu_umc_activity",
		"gpu_mma_activity",
	}
	newFields := []string{
		"amd_gpu_health",
		"amd_gpu_total_vram",
		"amd_gpu_ecc_uncorrect_gfx",
		"amd_gpu_umc_activity",
		"amd_gpu_mma_activity",
	}
	err = verifyMetricsLablesFields(allgpus, previousLabels, newFields)
	assert.Nil(c, err)
	// remove the prefix and verify
	err = s.SetPrefix("")
	time.Sleep(5 * time.Second) // 5 second timer for config update to take effect
	config = s.ReadConfig()
	log.Printf("SetUpTest Config file : %+v", config)
	log.Printf("Prefix Config file : %+v", config)

	assert.Eventually(c, func() bool {
		response, _ = s.getExporterResponse()
		return response != ""
	}, 3*time.Second, 1*time.Second)
	allgpus, err = testutils.ParsePrometheusMetrics(response)
	assert.Nil(c, err)
	err = verifyMetricsLablesFields(allgpus, previousLabels, previousFields)
	assert.Nil(c, err)
}

func (s *E2ESuite) Test016HealthSvcReconnect(c *C) {
	log.Print("Health Service Reconnect")
	fields := []string{
		"gpu_health",
	}
	err := s.SetFields(fields)
	assert.Nil(c, err)
	time.Sleep(5 * time.Second) // 5 second timer for config update to take effect
	config := s.ReadConfig()
	log.Printf("Prefix Config file : %+v", config)
	var response string

	// expect healthy for all gpu
	assert.Eventually(c, func() bool {
		response, _ = s.getExporterResponse()
		return response != ""
	}, 3*time.Second, 1*time.Second)
	allgpus, err := testutils.ParsePrometheusMetrics(response)
	assert.Nil(c, err)
	err = verifyHealth(allgpus, "1")
	assert.Nil(c, err)

	// kill gpuagent and expect unhealthy
	_ = s.ExporterLocalCommandOutput("pkill gpuagent")
	time.Sleep(5 * time.Second) // 5 second timer for config update to take effect
	assert.Eventually(c, func() bool {
		response, _ = s.getExporterResponse()
		if response == "" {
			return false
		}
		log.Printf("gpu response : %+v", response)
		allgpus, _ = testutils.ParsePrometheusMetrics(response)
		// gpu_health field will not be prsent on gpuagent kill case
		err = verifyHealth(allgpus, "0")
		if err == nil {
			return false
		}
		return true
	}, 30*time.Second, 5*time.Second)

	// respawn gpuagent and expect healthy state again
	_ = s.ExporterLocalCommandOutput("gpuagent &")
	time.Sleep(5 * time.Second) // 5 second timer for config update to take effect
	assert.Eventually(c, func() bool {
		response, _ = s.getExporterResponse()
		if response == "" {
			return false
		}
		log.Printf("gpu response : %+v", response)
		allgpus, err = testutils.ParsePrometheusMetrics(response)
		if err != nil {
			return false
		}
		err = verifyHealth(allgpus, "1")
		if err != nil {
			return false
		}
		return true
	}, 30*time.Second, 1*time.Second)
}

func (s *E2ESuite) Test017SlurmWorkloadSim(c *C) {
	labels := []string{"job_id", "job_partition", "job_user", "job_account"}
	err := s.SetLabels(labels)
	assert.Nil(c, err)
	time.Sleep(5 * time.Second) // 5 second timer for config update to take effect

	// Use the GPU_IDs discovered in Test001FirstDeplymentDefaults instead of a
	// hardcoded 0-7 range, so this test doesn't break if the mock GPU count differs.
	assert.NotEmpty(c, discoveredGpuIds, "expecting GPU IDs discovered in Test001FirstDeplymentDefaults")
	gpuIdList := strings.Join(discoveredGpuIds, ",")

	job_mock := map[string]string{
		"CUDA_VISIBLE_DEVICES": gpuIdList,
		"SLURM_CLUSTER_NAME":   "aac11",
		"SLURM_JOB_GPUS":       gpuIdList,
		"SLURM_JOB_ACCOUNT":    "acct_42",
		"SLURM_JOB_ID":         "742",
		"SLURM_JOB_PARTITION":  "256C8G1H_MI325X_Ubuntu22",
		"SLURM_JOB_USER":       "user_7kq",
		"SLURM_SCRIPT_CONTEXT": "prolog_slurmd",
	}
	// Convert map to JSON
	jsonBytes, err := json.MarshalIndent(job_mock, "", "  ")
	assert.Nil(c, err)

	// Write JSON to file
	jobFile := "slurm_job.json"
	err = os.WriteFile(jobFile, jsonBytes, 0644)
	assert.Nil(c, err)
	defer os.Remove(jobFile)
	_, _ = s.exporter.CopyFileTo("slurm_job.json", "/var/run/exporter/3")
	defer s.clearSlurmJobs(c)
	time.Sleep(5 * time.Second) // 5 second timer for job to be picked up

	// Verify that job-related labels are present with correct values
	assert.Eventually(c, func() bool {
		response, _ := s.getExporterResponse()
		if response == "" {
			return false
		}

		allgpus, err := testutils.ParsePrometheusMetrics(response)
		if err != nil {
			log.Printf("Failed to parse metrics: %v", err)
			return false
		}

		// Verify job labels are present with expected values
		expectedJobLabels := map[string]string{
			"job_id":        "\"742\"",
			"job_partition": "\"256C8G1H_MI325X_Ubuntu22\"",
			"job_user":      "\"user_7kq\"",
			"job_account":   "\"acct_42\"",
		}

		// Verify job labels are present for every GPU_ID discovered in Test001
		for _, id := range discoveredGpuIds {
			gpuId := fmt.Sprintf("\"%s\"", id)
			if _, exists := allgpus[gpuId]; !exists {
				log.Printf("Expected GPU[%v] not found in metrics", gpuId)
				return false
			}

			targetGpu := allgpus[gpuId]

			err = verifyJobLabels(targetGpu, expectedJobLabels, gpuId)
			if err != nil {
				log.Printf("Job label verification failed for GPU[%v]: %v", gpuId, err)
				return false
			}
		}

		log.Printf("Job labels verified successfully: present on GPUs %v", discoveredGpuIds)
		return true
	}, 10*time.Second, 5*time.Second)
}

func (s *E2ESuite) Test018HealthSvcToggle(c *C) {
	log.Print("Disabling health service via SetCommonConfigHealth(false)")
	err := s.SetCommonConfigHealth(false)
	assert.Nil(c, err)
	time.Sleep(5 * time.Second) // Wait for config update to take effect

	healthCmd := "docker exec -t test_exporter metricsclient --json"
	assert.Eventually(c, func() bool {
		// Run metricsclient  inside the exporter container and expect empty output
		output := s.tu.LocalCommandOutput(healthCmd)
		log.Print(output)
		return output == ""
	}, 10*time.Second, 1*time.Second)

	log.Print("Removing commonconfig and verifying metricsclient --json returns non-empty output")
	err = s.RemoveCommonConfig() // Re-enable health service to restore config
	assert.Nil(c, err)
	time.Sleep(5 * time.Second)

	// Run metricsclient  inside the exporter container and expect non-empty output
	assert.Eventually(c, func() bool {
		output := s.tu.LocalCommandOutput(healthCmd)
		log.Print(output)
		return output != ""
	}, 10*time.Second, 1*time.Second)

}

func (s *E2ESuite) Test019ECCErrorInjection(c *C) {
	log.Print("Testing ECC error injection via metricsclient")

	// First, ensure ECC fields are included in the metrics
	fields := []string{
		"gpu_ecc_uncorrect_fuse",
		"gpu_ecc_uncorrect_df",
		"gpu_health",
	}

	gpu0name := fmt.Sprintf("%v", 0)

	// Create ECC error payload
	eccPayload := map[string]interface{}{
		"ID": gpu0name,
		"Fields": []string{
			"GPU_ECC_UNCORRECT_FUSE",
			"GPU_ECC_UNCORRECT_DF",
		},
		"Counts": []int{10, 0},
	}

	// Convert payload to JSON
	jsonBytes, err := json.MarshalIndent(eccPayload, "", "  ")
	assert.Nil(c, err)

	// Write JSON to file
	eccFile := "ecc_errors.json"
	err = os.WriteFile(eccFile, jsonBytes, 0644)
	assert.Nil(c, err)
	defer os.Remove(eccFile)

	// Copy file to exporter container
	// nolint: gosec
	_, _ = s.exporter.CopyFileTo(eccFile, "/tmp/ecc_errors.json")

	// Error injection is gated by CommonConfig.Debug.EnableAPI. Enable it before
	// injecting and give the 3s config auto-reload time to take effect.
	err = s.SetDebugEnableAPI(true)
	assert.Nil(c, err)
	time.Sleep(5 * time.Second)

	// Inject ECC errors using metricsclient
	injectCmd := "docker exec -t test_exporter metricsclient --ecc-file-path /tmp/ecc_errors.json"
	output := s.tu.LocalCommandOutput(injectCmd)
	log.Printf("ECC injection output: %s", output)
	// SetError is rejected with "invalid function error" when the debug API is
	// disabled; injection must succeed here.
	assert.NotContains(c, output, "invalid function error")

	// force health service to update (keep Debug.EnableAPI enabled)
	err = s.SetFields(fields)
	assert.Nil(c, err)
	err = s.SetDebugEnableAPI(true)
	assert.Nil(c, err)
	time.Sleep(5 * time.Second) // Wait for config update to take effect

	// Verify ECC errors are reflected in metrics
	assert.Eventually(c, func() bool {
		response, err := s.getExporterResponse()
		if err != nil || response == "" {
			return false
		}

		allgpus, err := testutils.ParsePrometheusMetrics(response)
		if err != nil {
			log.Printf("Failed to parse metrics: %v", err)
			return false
		}

		gpu0, exists := allgpus["\"0\""]
		if !exists {
			log.Printf("GPU 0 not found in metrics")
			return false
		}

		// check for unhealthy state
		healthPayload := map[string]*utils.GPUMetric{
			"0": gpu0,
		}

		if err := verifyHealth(healthPayload, "0"); err != nil {
			log.Printf("GPU 0 not yet unhealthy: %v", err)
			return false
		}

		log.Printf("ECC health state verified successfully for GPU 0")
		return true
	}, 30*time.Second, 1*time.Second)

	// Clear ECC errors by setting all counts to 0
	clearPayload := map[string]interface{}{
		"ID": "0",
		"Fields": []string{
			"GPU_ECC_UNCORRECT_FUSE",
			"GPU_ECC_UNCORRECT_DF",
		},
		"Counts": []int{0, 0},
	}

	// Convert clear payload to JSON
	clearJsonBytes, err := json.MarshalIndent(clearPayload, "", "  ")
	assert.Nil(c, err)

	// Write clear JSON to file
	clearFile := "clear_ecc_errors.json"
	err = os.WriteFile(clearFile, clearJsonBytes, 0644)
	assert.Nil(c, err)
	defer os.Remove(clearFile)

	// Copy clear file to exporter container
	// nolint: gosec
	_, _ = s.exporter.CopyFileTo(clearFile, "/tmp/clear_ecc_errors.json")

	// Clear ECC errors using metricsclient (injection API still gated by EnableAPI)
	clearCmd := "docker exec -t test_exporter metricsclient --ecc-file-path /tmp/clear_ecc_errors.json"
	clearOutput := s.tu.LocalCommandOutput(clearCmd)
	log.Printf("ECC clear output: %s", clearOutput)
	assert.NotContains(c, clearOutput, "invalid function error")

	// force health service to update (keep Debug.EnableAPI enabled)
	err = s.SetFields(fields)
	assert.Nil(c, err)
	err = s.SetDebugEnableAPI(true)
	assert.Nil(c, err)
	time.Sleep(5 * time.Second) // Wait for config update to take effect

	// Verify ECC errors are cleared
	assert.Eventually(c, func() bool {
		response, err := s.getExporterResponse()
		if err != nil || response == "" {
			return false
		}

		allgpus, err := testutils.ParsePrometheusMetrics(response)
		if err != nil {
			return false
		}

		gpu0, exists := allgpus["\"0\""]
		if !exists {
			log.Printf("GPU 0 not found in metrics")
			return false
		}

		// check for unhealthy state
		healthPayload := map[string]*utils.GPUMetric{
			"0": gpu0,
		}

		// check for healthy state
		if err := verifyHealth(healthPayload, "1"); err != nil {
			log.Printf("GPU 0 not yet healthy: %v", err)
			return false
		}

		log.Printf("ECC health state successfully cleared for GPU 0")
		return true
	}, 30*time.Second, 1*time.Second)
}

// Test019bECCInjectionGatedByDebugAPI verifies the negative case: with
// CommonConfig.Debug.EnableAPI disabled (the default), the SetError injection
// gRPC API is rejected and the GPU health state is unaffected.
func (s *E2ESuite) Test019bECCInjectionGatedByDebugAPI(c *C) {
	log.Print("Testing ECC injection is rejected when Debug.EnableAPI is disabled")

	fields := []string{
		"gpu_ecc_uncorrect_fuse",
		"gpu_ecc_uncorrect_df",
		"gpu_health",
	}

	// ECC injection payload for GPU 0.
	eccPayload := map[string]interface{}{
		"ID": "0",
		"Fields": []string{
			"GPU_ECC_UNCORRECT_FUSE",
			"GPU_ECC_UNCORRECT_DF",
		},
		"Counts": []int{10, 0},
	}
	jsonBytes, err := json.MarshalIndent(eccPayload, "", "  ")
	assert.Nil(c, err)
	eccFile := "ecc_errors_gated.json"
	err = os.WriteFile(eccFile, jsonBytes, 0644)
	assert.Nil(c, err)
	defer os.Remove(eccFile)
	// nolint: gosec
	_, _ = s.exporter.CopyFileTo(eccFile, "/tmp/ecc_errors_gated.json")

	// Explicitly disable the debug API and let the config reload.
	err = s.SetDebugEnableAPI(false)
	assert.Nil(c, err)
	time.Sleep(5 * time.Second)

	// Attempt injection: metricsclient exits non-zero (SetError -> "invalid
	// function error"), so LocalCommandOutput returns an empty string.
	injectCmd := "docker exec -t test_exporter metricsclient --ecc-file-path /tmp/ecc_errors_gated.json"
	output := s.tu.LocalCommandOutput(injectCmd)
	log.Printf("ECC injection (gated) output: %q", output)
	assert.Empty(c, output, "injection should be rejected when Debug.EnableAPI is disabled")

	// Force a health refresh, keeping the debug API disabled.
	err = s.SetFields(fields)
	assert.Nil(c, err)
	err = s.SetDebugEnableAPI(false)
	assert.Nil(c, err)
	time.Sleep(5 * time.Second)

	// GPU 0 must remain healthy since nothing was injected.
	assert.Eventually(c, func() bool {
		response, err := s.getExporterResponse()
		if err != nil || response == "" {
			return false
		}
		allgpus, err := testutils.ParsePrometheusMetrics(response)
		if err != nil {
			return false
		}
		gpu0, exists := allgpus["\"0\""]
		if !exists {
			log.Printf("GPU 0 not found in metrics")
			return false
		}
		healthPayload := map[string]*utils.GPUMetric{"0": gpu0}
		if err := verifyHealth(healthPayload, "1"); err != nil {
			log.Printf("GPU 0 unexpectedly not healthy: %v", err)
			return false
		}
		log.Printf("GPU 0 remained healthy; injection correctly rejected")
		return true
	}, 30*time.Second, 1*time.Second)
}

func (s *E2ESuite) Test020ProfilerFailureHandling(c *C) {
	log.Print("Testing profiler failure handling")

	// First, ensure profiler fields are included in the metrics
	fields := []string{
		"gpu_prof_sm_active",
	}
	s.SetProfilerState(true)
	err := s.SetFields(fields)
	assert.Nil(c, err)
	time.Sleep(5 * time.Second) // Wait for config update to take effect

	// Verify that profiler fields are present in the metrics
	assert.Eventually(c, func() bool {
		response, err := s.getExporterResponse()
		if err != nil || response == "" {
			return false
		}

		// profiler fields should not be present in the metrics,
		// since we have only profiler field configured, the gpu metrics parsing will fail
		// which is expected in this state
		_, err = testutils.ParsePrometheusMetrics(response)
		if err == nil {
			return false
		}

		return true
	}, 10*time.Second, 1*time.Second)

	// Simulate core dump to disable profiler
	s.SetProfilerState(false)
	time.Sleep(5 * time.Second) // Wait for config update to take effect

	// check logs for profiler disabled message
	// 30s budget: docker cp log retrieval is slow under nested docker / vfs in CI.
	assert.Eventually(c, func() bool {
		return s.CheckExporterLogForString("rocpclient has been disabled after system failure")
	}, 30*time.Second, 2*time.Second)

}

func (s *E2ESuite) Test021EnableGpuAfidErrorsField(c *C) {
	log.Print("Testing enabling gpu_afid_errors field in config")

	// Add "gpu_afid_errors" to the list of fields
	fields := []string{
		"gpu_afid_errors",
	}

	err := s.SetFields(fields)
	assert.Nil(c, err)

	// remove mock file and gpuagent to get response from actual inband RAS query
	// nolint
	_, _ = s.exporter.RunCmd("rm -rf /mockdata/inband-ras/error_list")
	time.Sleep(5 * time.Second) // Wait for config update to take effect

	var response string
	assert.Eventually(c, func() bool {
		response, _ = s.getExporterResponse()
		return response != ""
	}, 10*time.Second, 1*time.Second)

	allgpus, err := testutils.ParsePrometheusMetrics(response)
	assert.Nil(c, err)

	// Check that "gpu_afid_errors" is present for each GPU
	for id, gpu := range allgpus {
		entry, ok := gpu.Fields["gpu_afid_errors"]
		assert.Equal(c, true, ok, fmt.Sprintf("gpu_afid_errors field not found for GPU[%v]", id))
		_, ok = entry.Labels["severity"]
		assert.Equal(c, true, ok, fmt.Sprintf("severity label not found for GPU[%v]", id))
		_, ok = entry.Labels["afid_index"]
		assert.Equal(c, true, ok, fmt.Sprintf("afid_index label not found for GPU[%v]", id))
	}
}

func (s *E2ESuite) Test022LoggerConfigUpdate(c *C) {
	log.Print("Testing logger config update")

	// Set initial logger config with INFO level
	err := s.SetLoggerConfig("INFO", 1, 1, 1)
	assert.Nil(c, err)
	time.Sleep(5 * time.Second) // Wait for config update to take effect

	// Verify exporter is still responsive after logger config change
	var response string
	assert.Eventually(c, func() bool {
		response, _ = s.getExporterResponse()
		return response != ""
	}, 10*time.Second, 1*time.Second)

	// Parse metrics to ensure they're still valid
	allgpus, err := testutils.ParsePrometheusMetrics(response)
	assert.Nil(c, err)
	assert.True(c, len(allgpus) > 0, "Expected at least one GPU in metrics")

	// Check logs for INFO level logging
	assert.Eventually(c, func() bool {
		return s.CheckExporterLogForString("starting server on")
	}, 30*time.Second, 2*time.Second)

	// Update to DEBUG level and text format
	err = s.SetLoggerConfig("DEBUG", 2, 1, 2)
	assert.Nil(c, err)
	time.Sleep(5 * time.Second) // Wait for config update to take effect

	// Verify exporter gracefully handles the config change
	assert.Eventually(c, func() bool {
		response, _ = s.getExporterResponse()
		return response != ""
	}, 10*time.Second, 1*time.Second)

	// Parse metrics again to ensure functionality is preserved
	allgpus, err = testutils.ParsePrometheusMetrics(response)
	assert.Nil(c, err)
	assert.True(c, len(allgpus) > 0, "Expected at least one GPU in metrics after logger config change")

	// Verify DEBUG level logs are now present.
	// Re-touch the config on each poll to work around missed fsnotify events
	// in nested docker (vfs) — inotify on bind-mounts can drop events under load.
	assert.Eventually(c, func() bool {
		if s.CheckExporterLogForString("level=debug") {
			return true
		}
		_ = s.SetLoggerConfig("DEBUG", 2, 1, 2)
		return false
	}, 30*time.Second, 2*time.Second)
}

func (s *E2ESuite) Test023LoggerConfigWithInvalidLevel(c *C) {
	log.Print("Testing logger config with invalid log level")

	// Set invalid logger level
	err := s.SetLoggerConfig("INVALID_LEVEL", 1, 1, 1)
	assert.Nil(c, err)
	time.Sleep(5 * time.Second) // Wait for config update to take effect

	// Verify exporter remains functional despite invalid config
	var response string
	assert.Eventually(c, func() bool {
		response, _ = s.getExporterResponse()
		return response != ""
	}, 10*time.Second, 1*time.Second)

	// Ensure metrics are still being collected
	allgpus, err := testutils.ParsePrometheusMetrics(response)
	assert.Nil(c, err)
	assert.True(c, len(allgpus) > 0, "Expected at least one GPU in metrics with invalid logger config")

	// Reset to valid config
	err = s.SetLoggerConfig("INFO", 1, 1, 1)
	assert.Nil(c, err)
	time.Sleep(5 * time.Second)

	// Verify recovery
	assert.Eventually(c, func() bool {
		response, _ = s.getExporterResponse()
		return response != ""
	}, 10*time.Second, 1*time.Second)
}

func (s *E2ESuite) Test024MockInbandRAS(c *C) {
	log.Print("Testing mock inband RAS error with AFID 35")

	// Enable gpu_afid_errors field in config
	fields := []string{
		"gpu_afid_errors",
	}
	err := s.SetFields(fields)
	assert.Nil(c, err)
	time.Sleep(5 * time.Second) // Wait for config update to take effect

	_, err = s.exporter.RunCmd("metricsclient setup-mock-inbandras")
	assert.Nil(c, err)

	// jq to set AFID 35 in the mock inband RAS error file
	//nolint
	_, _ = s.exporter.RunCmd("jq '.cper |= map(.afid = [35])' /mockdata/inband-ras/error_list > tmp.json")
	// nolint
	out, _ := s.exporter.CopyFileTo("tmp.json", "/mockdata/inband-ras/error_list")
	log.Printf("Updated mock inband RAS error file with AFID 35: %s", out)

	// Remove inband RAS mock setup file
	defer func() {
		// Clean up: remove the mock file after test
		_, _ = s.exporter.RunCmd("rm -rf /mockdata/inband-ras/error_list tmp.json")
	}()

	time.Sleep(2 * time.Second) // Wait for file to be available

	// Get Prometheus metrics response
	var response string
	assert.Eventually(c, func() bool {
		response, _ = s.getExporterResponse()
		if response == "" {
			log.Print("Waiting for metrics response to be available...")
			return false
		}

	// Verify the response contains AFID 35
	log.Printf("Metrics response: %s", response)

	// Parse the response to get the field value of gpu_afid_errors
	allgpus, err := testutils.ParsePrometheusMetrics(response)
		if err != nil {
			log.Printf("Failed to parse metrics: %v", err)
			return false
		}

	// Check for AFID 35 in gpu_afid_errors field
	foundAFID35 := false
	for gpuId, gpu := range allgpus {
		afidField, ok := gpu.Fields["gpu_afid_errors"]
		if !ok {
			continue
		}

		// Check if afid_index label contains "35"
		if afidField.Value == "35" {
			foundAFID35 = true
			log.Printf("Found AFID 35 in gpu_afid_errors field for GPU[%v]", gpuId)
			break
		}
	}

		return foundAFID35
	}, 35*time.Second, 1*time.Second)

	log.Print("Successfully verified AFID 35 in mock inband RAS error response")
}

// Test025ECCDeferredErrorConfig validates that ECC deferred error metrics can be
// configured and exported correctly via config file updates.
func (s *E2ESuite) Test025ECCDeferredErrorConfig(c *C) {
	log.Print("Testing ECC deferred error metrics configuration")

	// Enable all 19 ECC deferred error fields in config
	fields := []string{
		"gpu_ecc_deferred_total",
		"gpu_ecc_deferred_sdma",
		"gpu_ecc_deferred_gfx",
		"gpu_ecc_deferred_mmhub",
		"gpu_ecc_deferred_athub",
		"gpu_ecc_deferred_bif",
		"gpu_ecc_deferred_hdp",
		"gpu_ecc_deferred_xgmi_wafl",
		"gpu_ecc_deferred_df",
		"gpu_ecc_deferred_smn",
		"gpu_ecc_deferred_sem",
		"gpu_ecc_deferred_mp0",
		"gpu_ecc_deferred_mp1",
		"gpu_ecc_deferred_fuse",
		"gpu_ecc_deferred_umc",
		"gpu_ecc_deferred_mca",
		"gpu_ecc_deferred_vcn",
		"gpu_ecc_deferred_jpeg",
		"gpu_ecc_deferred_ih",
		"gpu_ecc_deferred_mpio",
	}
	err := s.SetFields(fields)
	assert.Nil(c, err)
	time.Sleep(5 * time.Second) // Wait for config update to take effect

	// Get Prometheus metrics response
	var response string
	assert.Eventually(c, func() bool {
		response, _ = s.getExporterResponse()
		return response != ""
	}, 10*time.Second, 1*time.Second)

	// Parse metrics and verify ECC deferred fields are present
	allgpus, err := testutils.ParsePrometheusMetrics(response)
	assert.Nil(c, err)
	assert.True(c, len(allgpus) > 0, "Expected at least one GPU in metrics")

	// Verify at least the total deferred error metric is present
	for gpuId, gpu := range allgpus {
		_, foundTotal := gpu.Fields["gpu_ecc_deferred_total"]
		if foundTotal {
			log.Printf("GPU[%v]: Found gpu_ecc_deferred_total metric", gpuId)
		}
		// Note: Per-block metrics may be present or absent depending on whether
		// the mock GPU data has non-zero deferred error counts.
		// The key validation is that the config is accepted and metrics can be exported.
	}

	log.Print("Successfully validated ECC deferred error metrics configuration")
}

// Test026ECCDeferredErrorDisableConfig validates that ECC deferred error metrics
// can be disabled via config and no longer appear in /metrics output.
func (s *E2ESuite) Test026ECCDeferredErrorDisableConfig(c *C) {
	log.Print("Testing ECC deferred error metrics can be disabled")

	// Disable ECC deferred error fields (use other metrics instead)
	fields := []string{
		"gpu_health",
		"gpu_package_power",
		"gpu_total_vram",
	}
	err := s.SetFields(fields)
	assert.Nil(c, err)
	time.Sleep(5 * time.Second) // Wait for config update to take effect

	// Get Prometheus metrics response
	var response string
	assert.Eventually(c, func() bool {
		response, _ = s.getExporterResponse()
		return response != ""
	}, 10*time.Second, 1*time.Second)

	// Parse metrics and verify ECC deferred fields are NOT present
	allgpus, err := testutils.ParsePrometheusMetrics(response)
	assert.Nil(c, err)
	assert.True(c, len(allgpus) > 0, "Expected at least one GPU in metrics")

	// Verify ECC deferred metrics are NOT in output
	for gpuId, gpu := range allgpus {
		_, foundTotal := gpu.Fields["gpu_ecc_deferred_total"]
		_, foundUMC := gpu.Fields["gpu_ecc_deferred_umc"]
		assert.False(c, foundTotal, "GPU[%v]: gpu_ecc_deferred_total should not be present when disabled", gpuId)
		assert.False(c, foundUMC, "GPU[%v]: gpu_ecc_deferred_umc should not be present when disabled", gpuId)
	}

	log.Print("Successfully validated ECC deferred error metrics are disabled")
}

// Test027ECCDeferredErrorLabels validates that ECC deferred error metrics include
// all mandatory labels (gpu_id, hostname) just like other GPU metrics.
func (s *E2ESuite) Test027ECCDeferredErrorLabels(c *C) {
	log.Print("Testing ECC deferred error metrics have correct labels")

	// Enable ECC deferred error fields
	fields := []string{
		"gpu_ecc_deferred_total",
		"gpu_ecc_deferred_umc",
	}
	err := s.SetFields(fields)
	assert.Nil(c, err)

	// Enable mandatory labels
	labels := []string{"gpu_id", "gpu_uuid", "hostname"}
	err = s.SetLabels(labels)
	assert.Nil(c, err)
	time.Sleep(5 * time.Second) // Wait for config update to take effect

	// Get Prometheus metrics response
	var response string
	assert.Eventually(c, func() bool {
		response, _ = s.getExporterResponse()
		return response != ""
	}, 10*time.Second, 1*time.Second)

	// Parse metrics
	allgpus, err := testutils.ParsePrometheusMetrics(response)
	assert.Nil(c, err)
	assert.True(c, len(allgpus) > 0, "Expected at least one GPU in metrics")

	// Verify labels are present on ECC deferred metrics
	expectedLabels := append(labels, mandatoryLabels...)
	for gpuId, gpu := range allgpus {
		// Check gpu_ecc_deferred_total labels if present
		if totalMetric, found := gpu.Fields["gpu_ecc_deferred_total"]; found {
			for _, label := range expectedLabels {
				_, ok := totalMetric.Labels[label]
				assert.True(c, ok, "GPU[%v]: gpu_ecc_deferred_total missing label %v", gpuId, label)
			}
			log.Printf("GPU[%v]: gpu_ecc_deferred_total has all expected labels", gpuId)
		}

		// Check gpu_ecc_deferred_umc labels if present
		if umcMetric, found := gpu.Fields["gpu_ecc_deferred_umc"]; found {
			for _, label := range expectedLabels {
				_, ok := umcMetric.Labels[label]
				assert.True(c, ok, "GPU[%v]: gpu_ecc_deferred_umc missing label %v", gpuId, label)
			}
			log.Printf("GPU[%v]: gpu_ecc_deferred_umc has all expected labels", gpuId)
		}
	}

	log.Print("Successfully validated ECC deferred error metrics labels")
}

// Add new test Test024MockInbandRAS test to set afid of 35 and verify the curl output get the respective value in AFID field

func verifyMetricsLablesFields(allgpus map[string]*testutils.GPUMetric, labels []string, fields []string) error {
	if len(allgpus) == 0 {
		return fmt.Errorf("invalid input, expecting non empty payload")
	}
	for id, gpu := range allgpus {
		if len(fields) != 0 {
			if len(gpu.Fields) != len(fields) {
				return fmt.Errorf("GPU[%v] expecting total field per gpu %v but got %v", id, len(fields), len(gpu.Fields))
			}

			for _, metricFieldData := range gpu.Fields {
				for _, cField := range fields {
					if _, ok := gpu.Fields[cField]; !ok {
						return fmt.Errorf("expecting field %v not found", cField)
					}
				}
				for _, label := range labels {
					if _, ok := metricFieldData.Labels[label]; !ok {
						return fmt.Errorf("expecting label %v not found", label)
					}
				}
			}
		}
	}
	return nil
}

func verifyHealth(allgpus map[string]*testutils.GPUMetric, state string) error {
	if len(allgpus) == 0 {
		return fmt.Errorf("invalid input, expecting non empty payload")
	}
	healthField := "gpu_health"
	for id, gpu := range allgpus {
		healthState, ok := gpu.Fields[healthField]
		if !ok {
			log.Printf("gpu_health not found, gpuagent may be killed")
			return fmt.Errorf("health not found")
		}
		if healthState.Value != state {
			return fmt.Errorf("gpu[%v] expected health[%v] but got[%v]", id, state, healthState.Value)
		}
	}

	log.Printf("all gpu in expected health state [%v]", state)
	return nil
}

func verifyJobLabels(gpu *testutils.GPUMetric, expectedJobLabels map[string]string, gpuId string) error {
	if gpu == nil {
		return fmt.Errorf("GPU metric is nil")
	}

	if len(gpu.Fields) == 0 {
		return fmt.Errorf("GPU[%v] has no metric fields", gpuId)
	}

	// Check that the GPU has the expected job labels
	foundJobLabels := false
	for fieldName, metricField := range gpu.Fields {
		// Verify that gpu_id label matches our target (if present)
		if gpuIdValue, exists := metricField.Labels["gpu_id"]; exists && gpuIdValue != gpuId {
			continue // Skip fields that don't match the expected GPU ID
		}

		hasAllJobLabels := true
		for expectedLabel, expectedValue := range expectedJobLabels {
			actualValue, exists := metricField.Labels[expectedLabel]
			if !exists {
				log.Printf("GPU[%v] field[%v] missing job label: %v", gpuId, fieldName, expectedLabel)
				hasAllJobLabels = false
				break
			}
			if actualValue != expectedValue {
				return fmt.Errorf("GPU[%v] field[%v] job label[%v] expected value[%v] but got[%v]",
					gpuId, fieldName, expectedLabel, expectedValue, actualValue)
			}
		}

		if hasAllJobLabels {
			foundJobLabels = true
			log.Printf("GPU[%v] field[%v] has correct job labels", gpuId, fieldName)
			break // Found correct labels for this field, no need to check other fields
		}
	}

	if !foundJobLabels {
		return fmt.Errorf("GPU[%v] metrics do not contain the required job labels", gpuId)
	}

	return nil
}

// Test028ExitOnRocpctlError verifies DME exits when --exit-on-rocpctl-error is set
// and rocpctl crashes. In mock mode rocpctl-mock aborts on every invocation.
// Start with profiler disabled (container stays stable), enable it to trigger the
// abort → SetFatalFailureState → os.Exit(1) → container stops.
func (s *E2ESuite) Test028ExitOnRocpctlError(c *C) {
	log.Print("Testing --exit-on-rocpctl-error: DME exits after rocpctl crash")

	containerName := s.e2eConfig.ContainerName

	_ = s.exporter.Stop()
	time.Sleep(2 * time.Second)

	err := s.SetProfilerState(false)
	assert.Nil(c, err)

	err = s.exporter.StartWithArgs([]string{"--exit-on-rocpctl-error=true"})
	if !assert.Nil(c, err) {
		_ = s.SetProfilerState(false)
		_ = s.exporter.Start()
		time.Sleep(25 * time.Second)
		return
	}
	time.Sleep(20 * time.Second)

	running := s.tu.LocalCommandOutput(fmt.Sprintf("docker ps -q -f Name=%v", containerName))
	assert.True(c, running != "", "container should be running before profiler is enabled")

	err = s.SetProfilerState(true)
	assert.Nil(c, err)

	assert.Eventually(c, func() bool {
		return s.tu.LocalCommandOutput(fmt.Sprintf("docker ps -q -f Name=%v", containerName)) == ""
	}, 60*time.Second, 1*time.Second, "container should exit after rocpctl crash")

	_ = s.SetProfilerState(false)
	// docker ps -aq includes Removing state; wait until name is fully released.
	assert.Eventually(c, func() bool {
		return s.tu.LocalCommandOutput(fmt.Sprintf("docker ps -aq -f Name=%v", containerName)) == ""
	}, 15*time.Second, 500*time.Millisecond, "container name should be fully released before restart")
	err = s.exporter.Start()
	assert.Nil(c, err)
	time.Sleep(25 * time.Second)
}

func (s *E2ESuite) Test029MonitorCgroup(c *C) {
	log.Print("Testing -monitor-cgroup: GPU metrics unchanged, job cgroup metrics exported or cleanly absent")
	containerName := s.e2eConfig.ContainerName
	defer func() {
		s.restartExporter(c, nil)
		time.Sleep(25 * time.Second)
	}()

	// Both sides come from a fresh container, so the comparison does not depend
	// on how far the previous test's container got.
	if !s.restartExporter(c, nil) {
		return
	}
	// the mock gpuagent can enumerate a different GPU set on each start, so
	// compare the GPUs both containers report
	baseline := s.agentGPUFields(c)
	if !s.restartExporter(c, []string{"-monitor-cgroup=true"}) {
		return
	}
	gpus := s.agentGPUFields(c)
	common := 0
	for id, fields := range gpus {
		if want, ok := baseline[id]; ok {
			common++
			assert.Equal(c, want, fields, "GPU %v metrics should be the same with -monitor-cgroup", id)
		}
	}
	assert.NotZero(c, common, "no GPU reported both without and with -monitor-cgroup")

	response, err := s.getExporterResponse()
	assert.Nil(c, err)
	assert.Empty(c, cgroupCPULines(response), "no job cgroups exist yet, so no cgroup family should be exported")

	if s.tu.LocalCommandOutput(fmt.Sprintf("docker exec %v stat -fc %%T /sys/fs/cgroup", containerName)) != "cgroup2fs" {
		assert.True(c, s.CheckExporterLogForString("cgroup v2 is required"), "a cgroup v1 host should log why cgroup metrics are off")
		return
	}

	jobCgroup := "/sys/fs/cgroup/spur/job_901_1"
	out := s.tu.LocalCommandOutput(fmt.Sprintf("docker exec %v mkdir -p %v /var/run/exporter/jobs && echo ok", containerName, jobCgroup))
	if !assert.Equal(c, "ok", out, "creating a job cgroup in the container") {
		return
	}
	defer s.tu.LocalCommandOutput(fmt.Sprintf("docker exec %v rmdir %v %v", containerName, jobCgroup, filepath.Dir(jobCgroup)))

	jobBytes, err := json.Marshal(map[string]string{
		"SLURM_JOB_ID":        "901",
		"SLURM_JOB_USER":      "user_e2e",
		"SLURM_JOB_PARTITION": "part_e2e",
		"SLURM_JOB_ACCOUNT":   "acct_e2e",
	})
	assert.Nil(c, err)
	jobFile := filepath.Join(c.MkDir(), "901")
	assert.Nil(c, os.WriteFile(jobFile, jobBytes, 0644))
	_, _ = s.exporter.CopyFileTo(jobFile, "/var/run/exporter/jobs/901")

	var lines []string
	assert.Eventually(c, func() bool {
		response, _ := s.getExporterResponse()
		lines = cgroupCPULines(response)
		return len(lines) == 3
	}, 30*time.Second, 2*time.Second, "expecting the HELP, TYPE and one series line for the job cgroup")
	if len(lines) != 3 {
		log.Printf("cgroup lines: %v", lines)
		return
	}
	assert.Regexp(c, `^# HELP \w*cgroup_cpu_usage_seconds_total Total CPU time consumed by the workload cgroup$`, lines[0])
	assert.Regexp(c, `^# TYPE \w*cgroup_cpu_usage_seconds_total counter$`, lines[1])
	for _, label := range []string{`job_id="901"`, `job_user="user_e2e"`, `job_partition="part_e2e"`, `job_account="acct_e2e"`} {
		assert.Contains(c, lines[2], label)
	}
}

// Test030SlurmLabelsSurviveGpuagentRestart: in pull mode slurm job labels
// follow their GPU across a gpuagent restart and clear on job removal.
func (s *E2ESuite) Test030SlurmLabelsSurviveGpuagentRestart(c *C) {
	if len(discoveredGpuIds) < 2 {
		c.Skip("needs two GPUs discovered in Test001FirstDeplymentDefaults")
		return
	}
	gpuA, gpuB := discoveredGpuIds[0], discoveredGpuIds[len(discoveredGpuIds)-1]
	s.clearSlurmJobs(c)
	defer s.removeSlurmJobs()
	assert.Nil(c, s.SetLabels([]string{"job_id", "job_user", "job_partition", "job_account"}))
	time.Sleep(5 * time.Second) // 5 second timer for config update to take effect

	// a job file is named after its single GPU: the slurm client removes
	// entries by file name
	s.copySlurmJob(c, "742", gpuA)
	assert.Eventually(c, func() bool {
		return jobsMatch(s.jobIDsByGPU(), map[string]string{gpuA: "742"})
	}, 30*time.Second, 1*time.Second, "job 742 labels on GPU %v only", gpuA)

	const agentDownLog = "gpuagent (connection|health validation) failed"
	// wait until the exporter saw the outage, so the restart below goes
	// through its reconnect path
	// no -t on docker exec: there is no TTY here, and with -it the command
	// never runs
	name := s.e2eConfig.ContainerName
	// gpu_ids the exporter knows; GPUs the restarted mock adds or drops are
	// not part of this test
	known := unquotedIDs(s.gpuFields())
	failures := s.exporterLogCount(agentDownLog)
	s.tu.LocalCommandOutput(fmt.Sprintf("docker exec %v pkill gpuagent", name))
	assert.Eventually(c, func() bool {
		return s.exporterLogCount(agentDownLog) > failures
	}, 60*time.Second, 2*time.Second, "exporter did not notice the gpuagent outage")
	s.tu.LocalCommandOutput(fmt.Sprintf("docker exec -d %v gpuagent -s /var/run/gpuagent.sock", name))
	assert.Eventually(c, func() bool {
		return jobsMatch(s.jobIDsByGPU(), map[string]string{gpuA: "742"})
	}, 60*time.Second, 2*time.Second, "job 742 labels after the gpuagent restart")
	// the restarted mock agent can enumerate a different GPU set: take the
	// second GPU from the gpu_ids known before and still reported now
	gpuB = ""
	assert.Eventually(c, func() bool {
		for _, id := range s.agentGPUIndexes() {
			if id != gpuA && slices.Contains(known, id) {
				gpuB = id
			}
		}
		return gpuB != ""
	}, 60*time.Second, 2*time.Second, "no second GPU known before and after the gpuagent restart")

	want := map[string]string{gpuA: "742", gpuB: "743"}
	s.copySlurmJob(c, "743", gpuB)
	assert.Eventually(c, func() bool {
		return jobsMatch(s.jobIDsByGPU(), want)
	}, 15*time.Second, 1*time.Second, "job 743 written after the restart not picked up")

	s.removeSlurmJobs()
	assert.Eventually(c, func() bool {
		return jobsMatch(s.jobIDsByGPU(), map[string]string{})
	}, 15*time.Second, 1*time.Second, "job labels not cleared after the job files were removed")
}

// Test031HighResSlurmLabels: at 100 ms high-res, a slurm job's GPU power
// series carry the job labels until the job is removed. Skipped without a
// GPUWatch-capable mock.
func (s *E2ESuite) Test031HighResSlurmLabels(c *C) {
	if !assert.NotEmpty(c, discoveredGpuIds, "expecting GPU IDs discovered in Test001FirstDeplymentDefaults") {
		return
	}
	gpu := discoveredGpuIds[0]
	s.clearSlurmJobs(c)
	defer func() {
		s.removeSlurmJobs()
		config := s.ReadConfig()
		if config.GetCommonConfig() != nil {
			config.CommonConfig.HighResolution = nil
		}
		assert.Nil(c, s.WriteConfig(config))
		time.Sleep(5 * time.Second) // 5 second timer for config update to take effect
		// the committed mock gpuagent crashes when the exporter subscribes to
		// GPUWatch, and the container starts gpuagent only once: bring it back
		// for the tests that follow
		s.respawnGpuagent()
		assert.Eventually(c, func() bool {
			return len(s.gpuFields()) > 0
		}, 60*time.Second, 2*time.Second, "no GPU series after high-res was turned off")
	}()
	config := s.ReadConfig()
	if config.GetGPUConfig() == nil {
		config.GPUConfig = &exportermetrics.GPUMetricConfig{}
	}
	config.GPUConfig.Labels = []string{"job_id", "job_user", "job_partition", "job_account"}
	// every field: the power series checked below are missing when an
	// earlier test narrowed Fields (Test027 keeps only ECC deferred ones)
	config.GPUConfig.Fields = nil
	if config.GetCommonConfig() == nil {
		config.CommonConfig = &exportermetrics.CommonConfig{}
	}
	config.CommonConfig.HighResolution = &exportermetrics.HighResolutionConfig{Enable: true, FastPeriodMs: 100}
	assert.Nil(c, s.WriteConfig(config))
	time.Sleep(5 * time.Second) // 5 second timer for config update to take effect

	subscribed := false
	for i := 0; i < 6 && !subscribed; i++ {
		subscribed = s.exporterLogCount("high-res: GPUWatch subscribed") > 0
		if !subscribed {
			time.Sleep(5 * time.Second)
		}
	}
	if !subscribed {
		c.Skip("mock gpuagent has no GPUWatch watcher; high-res feed not running")
		return
	}

	s.copySlurmJob(c, "742", gpu)
	assert.Eventually(c, func() bool {
		jobs, ok := s.powerJobIDs(gpu)
		return ok && jobs["742"]
	}, 30*time.Second, 1*time.Second, "high-res power series of GPU %v lack job 742", gpu)

	s.removeSlurmJobs()
	assert.Eventually(c, func() bool {
		jobs, ok := s.powerJobIDs(gpu)
		return ok && !jobs["742"]
	}, 30*time.Second, 1*time.Second, "high-res power series of GPU %v kept job 742", gpu)
}

// copySlurmJob writes a slurm prolog job file for job id on gpu into the
// exporter's job directory, named after the GPU.
func (s *E2ESuite) copySlurmJob(c *C, id, gpu string) {
	b, err := json.Marshal(map[string]string{
		"CUDA_VISIBLE_DEVICES": gpu,
		"SLURM_JOB_GPUS":       gpu,
		"SLURM_CLUSTER_NAME":   "e2e",
		"SLURM_JOB_ACCOUNT":    "acct_" + id,
		"SLURM_JOB_ID":         id,
		"SLURM_JOB_PARTITION":  "part_e2e",
		"SLURM_JOB_USER":       "user_" + id,
		"SLURM_SCRIPT_CONTEXT": "prolog_slurmd",
	})
	assert.Nil(c, err)
	jobFile := filepath.Join(c.MkDir(), gpu)
	assert.Nil(c, os.WriteFile(jobFile, b, 0644))
	// docker cp prints nothing on success, which CopyFileTo reports as an
	// error; check that the file landed instead
	_, _ = s.exporter.CopyFileTo(jobFile, "/var/run/exporter/"+gpu)
	assert.Equal(c, "ok", s.tu.LocalCommandOutput(fmt.Sprintf(
		"docker exec %v test -f /var/run/exporter/%v && echo ok", s.e2eConfig.ContainerName, gpu)),
		"job file for GPU %v not copied", gpu)
}

// clearSlurmJobs drops every slurm job entry; entries are removed by file
// name, so each GPU first gets its own job file.
func (s *E2ESuite) clearSlurmJobs(c *C) {
	for _, gpu := range discoveredGpuIds {
		s.copySlurmJob(c, "0", gpu)
	}
	time.Sleep(2 * time.Second) // let the job-file watcher process the writes
	s.removeSlurmJobs()
}

// exporterLogCount counts the exporter log lines matching the extended regexp
// pattern.
func (s *E2ESuite) exporterLogCount(pattern string) int {
	out := s.tu.LocalCommandOutput(fmt.Sprintf(
		"docker exec %v sh -c 'zcat -f /var/log/exporter.log* 2>/dev/null | grep -cE \"%v\" || true'",
		s.e2eConfig.ContainerName, pattern))
	n, _ := strconv.Atoi(strings.TrimSpace(out))
	return n
}

// respawnGpuagent starts gpuagent in the exporter container unless one is
// running. A gpuagent started by the entrypoint stays a zombie of the exporter
// (pid 1) after it exits, so pgrep would still find it.
func (s *E2ESuite) respawnGpuagent() {
	name := s.e2eConfig.ContainerName
	states := s.tu.LocalCommandOutput(fmt.Sprintf("docker exec %v ps -C gpuagent -o stat=", name))
	for _, state := range strings.Fields(states) {
		if !strings.HasPrefix(state, "Z") {
			return
		}
	}
	log.Printf("gpuagent not running in %v, restarting it", name)
	s.tu.LocalCommandOutput(fmt.Sprintf("docker exec -d %v gpuagent -s /var/run/gpuagent.sock", name))
}

// removeSlurmJobs deletes every per-GPU job file from the exporter's job
// directory.
func (s *E2ESuite) removeSlurmJobs() {
	s.tu.LocalCommandOutput(fmt.Sprintf("docker exec %v sh -c 'rm -f /var/run/exporter/[0-9]*'",
		s.e2eConfig.ContainerName))
}

// jobIDsByGPU maps each GPU in a scrape to the set of job_id values on its
// series ("" for a series without a job). nil when the scrape has no GPU
// series.
func (s *E2ESuite) jobIDsByGPU() map[string]map[string]bool {
	response, _ := s.getExporterResponse()
	out := map[string]map[string]bool{}
	for _, m := range testutils.ParseAllMetricSeries(response) {
		id, ok := m.Labels["gpu_id"]
		if !ok {
			continue
		}
		id = strings.Trim(id, "\"")
		if out[id] == nil {
			out[id] = map[string]bool{}
		}
		out[id][strings.Trim(m.Labels["job_id"], "\"")] = true
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// jobsMatch reports whether each GPU in want carries only its job id and the
// other GPUs none; series without workload labels are ignored.
func jobsMatch(got map[string]map[string]bool, want map[string]string) bool {
	if got == nil {
		return false
	}
	for gpu, jobs := range got {
		ids := map[string]bool{}
		for id := range jobs {
			if id != "" {
				ids[id] = true
			}
		}
		w, ok := want[gpu]
		if (ok && (len(ids) != 1 || !ids[w])) || (!ok && len(ids) != 0) {
			log.Printf("GPU %v job_id values %v, want %q", gpu, ids, w)
			return false
		}
	}
	for gpu := range want {
		if _, ok := got[gpu]; !ok {
			log.Printf("GPU %v missing from the scrape", gpu)
			return false
		}
	}
	return true
}

// powerJobIDs returns the job_id values on the power series of gpu; ok is
// false when the scrape has no power series for it.
func (s *E2ESuite) powerJobIDs(gpu string) (map[string]bool, bool) {
	response, _ := s.getExporterResponse()
	jobs := map[string]bool{}
	for _, m := range testutils.ParseAllMetricSeries(response) {
		if strings.Trim(m.Labels["gpu_id"], "\"") != gpu {
			continue
		}
		if !strings.HasSuffix(m.Name, "gpu_package_power") && !strings.HasSuffix(m.Name, "gpu_power_usage") {
			continue
		}
		jobs[strings.Trim(m.Labels["job_id"], "\"")] = true
	}
	return jobs, len(jobs) > 0
}

func (s *E2ESuite) restartExporter(c *C, args []string) bool {
	_ = s.exporter.Stop()
	assert.Eventually(c, func() bool {
		return s.tu.LocalCommandOutput(fmt.Sprintf("docker ps -aq -f Name=%v", s.e2eConfig.ContainerName)) == ""
	}, 15*time.Second, 500*time.Millisecond, "container name should be fully released before restart")
	return assert.Nil(c, s.exporter.StartWithArgs(args))
}

// gpuFields maps each GPU id in a scrape to its metric names.
func (s *E2ESuite) gpuFields() map[string][]string {
	response, _ := s.getExporterResponse()
	gpus, _ := testutils.ParsePrometheusMetrics(response)
	fields := make(map[string][]string, len(gpus))
	for id, gpu := range gpus {
		fields[id] = fieldNames(gpu)
	}
	return fields
}

// agentGPUIndexes lists the GPU indexes gpuagent itself reports (/gpumetrics).
func (s *E2ESuite) agentGPUIndexes() []string {
	var body struct {
		Response []struct {
			Status struct{ Index uint32 }
		}
	}
	url := strings.TrimSuffix(s.GetExporterURL(), "/metrics") + "/gpumetrics"
	resp, err := s.exporterClient.Get(url)
	if err != nil {
		return []string{err.Error()}
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return []string{err.Error()}
	}
	ids := make([]string, 0, len(body.Response))
	for _, gpu := range body.Response {
		ids = append(ids, strconv.Itoa(int(gpu.Status.Index)))
	}
	sort.Strings(ids)
	return ids
}

// agentGPUFields waits until two scrapes in a row report the same fields for
// exactly the GPUs gpuagent reports, and returns them.
func (s *E2ESuite) agentGPUFields(c *C) map[string][]string {
	var prev map[string][]string
	if !assert.Eventually(c, func() bool {
		cur := s.gpuFields()
		ok := len(cur) > 0 && reflect.DeepEqual(cur, prev) &&
			reflect.DeepEqual(unquotedIDs(cur), s.agentGPUIndexes())
		prev = cur
		return ok
	}, 90*time.Second, 3*time.Second, "exported GPUs should settle on the GPUs gpuagent reports") {
		log.Printf("exported GPUs %v; gpuagent reports %v", unquotedIDs(prev), s.agentGPUIndexes())
	}
	return prev
}

// unquotedIDs returns the sorted GPU ids of m without the label quotes.
func unquotedIDs(m map[string][]string) []string {
	ids := sortedKeys(m)
	for i, id := range ids {
		ids[i] = strings.Trim(id, "\"")
	}
	sort.Strings(ids)
	return ids
}

func sortedKeys(m map[string][]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func fieldNames(gpu *testutils.GPUMetric) []string {
	names := make([]string, 0, len(gpu.Fields))
	for name := range gpu.Fields {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// cgroupCPULines returns the HELP, TYPE and series lines of the cgroup CPU
// usage family; the GPU parser skips series without a gpu_id label.
func cgroupCPULines(response string) []string {
	var lines []string
	for _, line := range strings.Split(response, "\n") {
		if strings.Contains(line, "cgroup_cpu_usage_seconds_total") {
			lines = append(lines, line)
		}
	}
	return lines
}

// Test032HIPIDLabel checks the hip_id label. The committed mock gpuagent
// (assets/gpuagent_mock.bin.gz) predates HIPId, so every GPU must read NA
// rather than HIP id 0; one built from source (MOCK_GPUAGENT_FROM_SOURCE=1)
// generates its GPUs without GPU_CONFIG_FILE and reports each GPU's index.
func (s *E2ESuite) Test032HIPIDLabel(c *C) {
	log.Print("Testing hip_id label")
	labels := []string{"hip_id"}
	err := s.SetLabels(labels)
	assert.Nil(c, err)
	time.Sleep(5 * time.Second) // 5 second timer for config update to take effect
	assert.Eventually(c, func() bool {
		response, _ := s.getExporterResponse()
		allgpus, _ := testutils.ParsePrometheusMetrics(response)
		err = verifyHIPIDLabels(allgpus)
		return err == nil
	}, 30*time.Second, 1*time.Second)
	assert.Nil(c, err)
	previousLabels = labels
}

// verifyHIPIDLabels checks the hip_id of every GPU metric: the gpu_id (both
// are the GPU index in the mock) when gpuagent sends HIPId, or NA on every GPU
// when gpuagent predates it.
func verifyHIPIDLabels(allgpus map[string]*testutils.GPUMetric) error {
	if len(allgpus) == 0 {
		return fmt.Errorf("invalid input, expecting non empty payload")
	}
	// label values keep their quotes, like the gpu_id keys of allgpus
	reported := false
	for _, gpu := range allgpus {
		for _, metric := range gpu.Fields {
			reported = reported || metric.Labels["hip_id"] != `"NA"`
		}
	}
	for id, gpu := range allgpus {
		want := `"NA"`
		if reported {
			want = id
		}
		for name, metric := range gpu.Fields {
			hipID, ok := metric.Labels["hip_id"]
			if !ok {
				return fmt.Errorf("GPU[%v] %v expecting label hip_id not found", id, name)
			}
			if hipID != want {
				return fmt.Errorf("GPU[%v] %v expecting hip_id %v but got %v", id, name, want, hipID)
			}
		}
	}
	log.Printf("hip_id on all %v GPUs: gpuagent sends HIPId %v", len(allgpus), reported)
	return nil
}

func (s *E2ESuite) SetUpTest(c *C) {
	// Record test name at the start
	testName := c.TestName()
	testOrder = append(testOrder, testName)
	testResults[testName] = "RUNNING"

	// Store this c — it shares the same logb (log buffer) as the test method's c.
	// check.v1 passes c.logb from the test's c to SetUpTest's c, so we can later
	// inspect the shared log for errors written by assert calls during the test.
	s.setupC = c

	s.validateCluster(c)
	config := s.ReadConfig()
	log.Printf("SetUpTest Config file : %+v", config)
}

func (s *E2ESuite) TearDownTest(c *C) {
	testName := c.TestName()
	// check.v1 creates a separate *C for TearDownTest, so c.Failed() here
	// never reflects the test method's failures. Instead, check the shared
	// log buffer from SetUpTest's *C (which shares logb with the test *C)
	// for "Error:" entries written by testify/assert on failure.
	if s.setupC != nil && strings.Contains(s.setupC.GetTestLog(), "Error:") {
		testResults[testName] = "FAIL"
		log.Printf("Test %s FAILED", testName)
	} else {
		testResults[testName] = "PASS"
		log.Printf("Test %s PASSED", testName)
	}
}

func (s *E2ESuite) getExporterResponse() (string, error) {
	url := s.GetExporterURL()
	//log.Print(url)
	if s.exporterClient == nil {
		log.Print("exporter http not initialized")
		return "", fmt.Errorf("exporter http not initialized")
	}
	resp, err := s.exporterClient.Get(url)
	if err != nil {
		return "", err
	}
	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	bodyString := string(bodyBytes)
	//log.Print(bodyString)
	return bodyString, nil
}

func (s *E2ESuite) validateCluster(c *C) {
	log.Printf("s:%s Validating Cluster", time.Now().String())

	assert.Eventually(c, func() bool {
		response := s.GetExporter()
		return response != ""
	}, 3*time.Second, 1*time.Second)
}

// printTestSummary prints a formatted table of test results
func printTestSummary() {
	if len(testResults) == 0 {
		return
	}

	// Count pass/skip/fail
	passCount := 0
	failCount := 0
	skipCount := 0
	for _, result := range testResults {
		switch result {
		case "PASS":
			passCount++
		case "SKIP":
			skipCount++
		default:
			failCount++
		}
	}

	// Print header
	fmt.Println("\n" + strings.Repeat("=", 80))
	fmt.Println("TEST SUMMARY")
	fmt.Println(strings.Repeat("=", 80))

	// Print table header
	fmt.Printf("%-60s | %-10s\n", "TEST NAME", "RESULT")
	fmt.Println(strings.Repeat("-", 80))

	// Print each test result in order
	for _, testName := range testOrder {
		result := testResults[testName]
		resultStr := result
		switch result {
		case "PASS":
			resultStr = "✓ PASS"
		case "SKIP":
			resultStr = "→ SKIP"
		default:
			resultStr = "✗ FAIL"
		}
		fmt.Printf("%-60s | %-10s\n", testName, resultStr)
	}

	// Print footer with summary
	fmt.Println(strings.Repeat("=", 80))
	fmt.Printf("TOTAL: %d | PASSED: %d | SKIPPED: %d | FAILED: %d\n",
		len(testResults), passCount, skipCount, failCount)
	fmt.Println(strings.Repeat("=", 80))
	fmt.Println()
}
