package hwr

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/ddvk/rmfakecloud/internal/config"
)

const (
	defaultHost = "https://cloud.myscript.com"
	apiPath     = "/api/v4.0/iink/batch"

	// JIIX jiix type
	JIIX = "application/vnd.myscript.jiix"
)

type HWRClient struct {
	Cfg *config.Config
}

func DoLangOverride(originalData []byte, overrideLang string) ([]byte, error) {
	var jsonData map[string]interface{}
	if err := json.Unmarshal(originalData, &jsonData); err != nil {
		return nil, fmt.Errorf("failed to parse json: %w", err)
	}

	config, ok := jsonData["configuration"].(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("configuration schema missing in json")
	}

	config["lang"] = overrideLang

	modifiedData, err := json.Marshal(jsonData)
	if err != nil {
		return nil, fmt.Errorf("failed to generate modified json: %w", err)
	}

	return modifiedData, nil
}

func (hwr *HWRClient) Configured() bool {
	return hwr.Cfg != nil && hwr.Cfg.HWRApplicationKey != "" && hwr.Cfg.HWRHmac != ""
}

func (hwr *HWRClient) Host() string {
	if hwr.Cfg != nil && hwr.Cfg.HWRHost != "" {
		return hwr.Cfg.HWRHost
	}
	return defaultHost
}

func (hwr *HWRClient) SendRequest(data []byte) (body []byte, err error) {
	return hwr.SendRequestContext(context.Background(), data, 0)
}

func (hwr *HWRClient) SendRequestContext(ctx context.Context, data []byte, maxBytes int64) (body []byte, err error) {
	if !hwr.Configured() {
		return nil, fmt.Errorf("no hwr key set")
	}
	if hwr.Cfg.HWRLangOverride != "" {
		overrideLang := hwr.Cfg.HWRLangOverride
		modifiedData, err := DoLangOverride(data, overrideLang)
		if err != nil {
			return nil, fmt.Errorf("failed to override language: %w", err)
		}
		data = modifiedData
	}

	appKey := hwr.Cfg.HWRApplicationKey
	fullkey := appKey + hwr.Cfg.HWRHmac
	mac := hmac.New(sha512.New, []byte(fullkey))
	mac.Write(data)
	result := hex.EncodeToString(mac.Sum(nil))

	client := http.Client{}

	req, err := http.NewRequestWithContext(ctx, "POST", hwr.Host()+apiPath, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", JIIX)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("applicationKey", appKey)
	req.Header.Set("hmac", result)

	res, err := client.Do(req)

	if err != nil {
		return
	}
	defer res.Body.Close()
	var reader io.Reader = res.Body
	if maxBytes > 0 {
		reader = io.LimitReader(reader, maxBytes+1)
	}
	body, err = io.ReadAll(reader)
	if err != nil {
		return
	}
	if maxBytes > 0 && int64(len(body)) > maxBytes {
		return nil, fmt.Errorf("hwr response too large")
	}

	if res.StatusCode != http.StatusOK {
		err = fmt.Errorf("not ok, Status: %d", res.StatusCode)
		return
	}

	return body, nil
}
