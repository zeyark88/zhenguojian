package core

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"duanjuapp/native/core/v5sign"
)

// 红果播放「匿名 V5 门」专用设备身份。
//
// 移植自 ch6vip/novel-sound 的 upstream/playback_identity.rs（源自
// Amor5207/lvguo-tv 的 minireel/passport 实现）：mini-reel 设备档案走
// 独立的 device_register（lq 站、xiaomi 渠道、73932 版本），响应可能带
// TTEncrypt 信封；注册成功后顺带做一次 app_alert_check 激活。该身份只属于
// 播放、不进设备池，空体时按 10 分钟节奏整身刷新一次。

const (
	hongguoAnonRegisterBase = "https://log5-applog-lq.fqnovel.com"
	hongguoAnonActivateBase = "https://log5-applog-lf.fqnovel.com"
	hongguoAnonRegisterPath = "/service/2/device_register/"
	hongguoAnonActivatePath = "/service/2/app_alert_check/"
	hongguoAnonUA           = "com.phoenix.read/73932 (Linux; U; Android 14; zh_CN; 23127PN0CC; Build/UKQ1.230804.001; Cronet/TTNetVersion:8d40f833 2026-03-03 QuicVersion:21ac1950 2025-11-18)"

	hongguoAnonIdentityTTL         = 2 * time.Hour
	hongguoAnonRegisterBackoff     = 30 * time.Second
	hongguoAnonEmptyRefreshSpacing = 10 * time.Minute
	hongguoAnonRegisterTimeout     = 4 * time.Second
	hongguoAnonActivateTimeout     = time.Second
)

// hongguoAnonDevice 是匿名门的 mini-reel 设备身份。
type hongguoAnonDevice struct {
	DeviceID   string
	InstallID  string
	CdID       string
	Openudid   string
	Clientudid string
	Egdi       string
}

type hongguoAnonState struct {
	device             hongguoAnonDevice
	hasDevice          bool
	expiresAt          time.Time
	lastEmptyRefresh   time.Time
	registerBlocked    time.Time
	registerBlockedSet bool
}

var (
	hongguoAnonMu    sync.Mutex
	hongguoAnonCache hongguoAnonState
)

// hongguoAnonIdentity 取（必要时先注册）匿名门设备身份。
func (downloader *Downloader) hongguoAnonIdentity(ctx context.Context) (hongguoAnonDevice, error) {
	hongguoAnonMu.Lock()
	defer hongguoAnonMu.Unlock()
	if hongguoAnonCache.hasDevice && time.Now().Before(hongguoAnonCache.expiresAt) {
		return hongguoAnonCache.device, nil
	}
	return downloader.hongguoAnonRegisterLocked(ctx)
}

// hongguoAnonRefreshAfterEmpty 在空体后整身刷新一次（10 分钟节奏）。
// 第三个返回值表示是否真的发起了刷新。
func (downloader *Downloader) hongguoAnonRefreshAfterEmpty(ctx context.Context, failedDeviceID string) (hongguoAnonDevice, bool, error) {
	hongguoAnonMu.Lock()
	defer hongguoAnonMu.Unlock()
	if !hongguoAnonCache.hasDevice || hongguoAnonCache.device.DeviceID != failedDeviceID {
		return hongguoAnonDevice{}, false, nil
	}
	now := time.Now()
	if !hongguoAnonCache.lastEmptyRefresh.IsZero() && now.Sub(hongguoAnonCache.lastEmptyRefresh) < hongguoAnonEmptyRefreshSpacing {
		return hongguoAnonDevice{}, false, nil
	}
	hongguoAnonCache.lastEmptyRefresh = now
	hongguoAnonCache.hasDevice = false
	device, err := downloader.hongguoAnonRegisterLocked(ctx)
	if err != nil {
		return hongguoAnonDevice{}, true, err
	}
	return device, true, nil
}

func (downloader *Downloader) hongguoAnonRegisterLocked(ctx context.Context) (hongguoAnonDevice, error) {
	if hongguoAnonCache.registerBlockedSet && time.Now().Before(hongguoAnonCache.registerBlocked) {
		return hongguoAnonDevice{}, errors.New("红果匿名身份注册冷却中")
	}
	registerCtx, cancel := context.WithTimeout(ctx, hongguoAnonRegisterTimeout)
	defer cancel()
	device, err := downloader.hongguoAnonRegister(registerCtx)
	if err != nil {
		hongguoAnonCache.registerBlocked = time.Now().Add(hongguoAnonRegisterBackoff)
		hongguoAnonCache.registerBlockedSet = true
		return hongguoAnonDevice{}, err
	}
	hongguoAnonCache.device = device
	hongguoAnonCache.hasDevice = true
	hongguoAnonCache.expiresAt = time.Now().Add(hongguoAnonIdentityTTL)
	hongguoAnonCache.registerBlockedSet = false
	return device, nil
}

// hongguoAnonRegister 注册 mini-reel 匿名设备并尽力激活一次。
func (downloader *Downloader) hongguoAnonRegister(ctx context.Context) (hongguoAnonDevice, error) {
	nowMs := time.Now().UnixMilli()
	cdid := hongguoRandomUUID()
	clientudid := hongguoRandomUUID()
	openudid := hongguoRandomHex(16)
	seed := make([]byte, 32)
	if _, err := rand.Read(seed); err != nil {
		return hongguoAnonDevice{}, err
	}

	header := map[string]any{
		"aid": 8662, "access": "wifi", "app_version": "7.3.9.32", "app_version_minor": "7.3.9.32",
		"channel": "xiaomi_8662_64", "device_brand": "Xiaomi", "device_manufacturer": "Xiaomi",
		"device_model": "23127PN0CC", "device_category": "phone", "device_platform": "android",
		"os": "Android", "os_api": 34, "os_version": "14", "density_dpi": 460,
		"display_density": "xxxhdpi", "resolution": "2670x1200", "language": "zh", "timezone": 8,
		"tz_name": "Asia/Shanghai", "tz_offset": 28800, "region": "CN", "package": "com.phoenix.read",
		"version_code": 73932, "manifest_version_code": 73932, "update_version_code": 73932,
		"apk_first_install_time": nowMs, "cdid": cdid, "clientudid": clientudid, "openudid": openudid,
		"cpu_abi": "arm64-v8a", "display_name": "红果免费短剧", "sdk_version": "3.7.2",
		"sdk_target_version": 29, "sdk_flavor": "china", "guest_mode": 0, "is_system_app": 0,
		"not_request_sender": 0, "oaid_may_support": true, "ipv6_list": []any{},
		"sim_serial_number": []any{},
		"custom": map[string]any{
			"is_android_fold": 0, "filter_warn": 0, "web_ua": "", "is_android_pad": 0, "client_ipv4": "",
		},
		"device_id": "0", "install_id": "0", "req_id": clientudid,
		"oaid": map[string]any{
			"req_id": cdid, "hw_id_version_code": "0", "take_ms": "6", "is_track_limited": "false",
			"query_times": "1", "id": cdid, "time": strconv.FormatInt(nowMs-200, 10),
		},
	}
	plain, err := json.Marshal(map[string]any{
		"magic_tag": "ss_app_log",
		"header":    header,
		"_gen_time": nowMs,
	})
	if err != nil {
		return hongguoAnonDevice{}, err
	}
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	if _, err := writer.Write(plain); err != nil {
		return hongguoAnonDevice{}, err
	}
	if err := writer.Close(); err != nil {
		return hongguoAnonDevice{}, err
	}
	normalized, err := hongguoNormalizeGzipHeader(compressed.Bytes())
	if err != nil {
		return hongguoAnonDevice{}, err
	}
	body := hongguoTTEncrypt(normalized, seed)

	ts := uint32(nowMs / 1000)
	query := hongguoSortedQuery([][2]string{
		{"ac", "wifi"}, {"aid", "8662"}, {"app_name", "novelread"}, {"cdid", cdid},
		{"channel", "xiaomi_8662_64"}, {"compliance_status", "0"}, {"device_brand", "Xiaomi"},
		{"device_platform", "android"}, {"device_type", "23127PN0CC"}, {"dpi", "460"},
		{"dragon_device_type", "phone"}, {"host_abi", "arm64-v8a"}, {"is_android_pad_screen", "0"},
		{"language", "zh"}, {"manifest_version_code", "73932"}, {"need_personal_recommend", "1"},
		{"openudid", openudid}, {"os", "android"}, {"os_api", "34"}, {"os_version", "14"},
		{"package", "com.phoenix.read"}, {"player_so_load", "1"}, {"pv_player", "73932"},
		{"resolution", "1200*2670"}, {"ssmix", "a"}, {"tt_data", "a"},
		{"ts", strconv.FormatInt(nowMs/1000, 10)}, {"update_version_code", "73932"},
		{"version_code", "73932"}, {"version_name", "7.3.9.32"}, {"_rticket", strconv.FormatInt(nowMs, 10)},
	})
	stampLE := [4]byte{byte(ts), byte(ts >> 8), byte(ts >> 16), byte(ts >> 24)}
	gorgonNonce := hongguoRandomUint16()
	bodySum := md5.Sum(body)

	target := hongguoAnonRegisterBase + hongguoAnonRegisterPath + "?" + query
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return hongguoAnonDevice{}, err
	}
	request.Header.Set("User-Agent", hongguoAnonUA)
	request.Header.Set("Content-Type", "application/octet-stream;tt-data=a")
	request.Header.Set("Accept", "application/json; charset=utf-8,application/x-protobuf")
	request.Header.Set("Content-Encoding", "gzip")
	request.Header.Set("X-Tt-Request-Tag", "t=0;n=1")
	request.Header.Set("Log-Encode-Type", "gzip")
	request.Header.Set("Lc", "102")
	request.Header.Set("Sdk-Version", "2")
	request.Header.Set("Passport-Sdk-Version", "60755")
	request.Header.Set("Passport-Sdk-Settings", "device_transfer_s_0,device_transfer_ab_1")
	request.Header.Set("X-SS-DP", "8662")
	request.Header.Set("X-Vc-Bdturing-Sdk-Version", "4.0.3.cn")
	request.Header.Set("X-Tt-Store-Region", "cn")
	request.Header.Set("X-Tt-Store-Region-Src", "did")
	request.Header.Set("X-Khronos", strconv.FormatUint(uint64(ts), 10))
	request.Header.Set("X-Argus", base64.StdEncoding.EncodeToString(stampLE[:]))
	request.Header.Set("X-SS-Req-Ticket", strconv.FormatInt(nowMs, 10))
	request.Header.Set("X-SS-STUB", hex.EncodeToString(bodySum[:]))
	request.Header.Set("X-Gorgon", v5sign.Gorgon(query, body, ts, gorgonNonce))

	response, err := downloader.doPreparedCatalogRequest(request, hongguoAnonRegisterTimeout, nil)
	if err != nil {
		return hongguoAnonDevice{}, fmt.Errorf("红果匿名身份注册失败: %w", err)
	}
	content, readErr := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	response.Body.Close()
	if readErr != nil {
		return hongguoAnonDevice{}, fmt.Errorf("红果匿名身份注册失败: %w", readErr)
	}
	if response.StatusCode != http.StatusOK {
		return hongguoAnonDevice{}, fmt.Errorf("红果匿名身份注册失败: HTTP %d", response.StatusCode)
	}
	if bytes.HasPrefix(content, hongguoTTEncryptMagic) {
		if content, err = hongguoTTDecryptResponse(content); err != nil {
			return hongguoAnonDevice{}, err
		}
	}
	var parsed map[string]any
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.UseNumber()
	if err := decoder.Decode(&parsed); err != nil || parsed == nil {
		return hongguoAnonDevice{}, errors.New("红果匿名身份注册返回格式异常")
	}
	deviceID := hongguoAnonPickID(parsed, "device_id_str", "device_id")
	installID := hongguoAnonPickID(parsed, "install_id_str", "install_id")
	if !hongguoAnonValidID(deviceID) || !hongguoAnonValidID(installID) {
		return hongguoAnonDevice{}, errors.New("红果匿名身份注册未返回有效设备号")
	}
	egdi := hongguoAnonPickID(parsed, "klink_egdi", "egdi")

	activateCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), hongguoAnonActivateTimeout)
	defer cancel()
	downloader.hongguoAnonActivate(activateCtx, deviceID, installID)

	return hongguoAnonDevice{
		DeviceID: deviceID, InstallID: installID, CdID: cdid,
		Openudid: openudid, Clientudid: clientudid, Egdi: egdi,
	}, nil
}

// hongguoAnonActivate 尽力调用 app_alert_check 激活，结果不影响注册。
func (downloader *Downloader) hongguoAnonActivate(ctx context.Context, deviceID, installID string) {
	query := hongguoSortedQuery([][2]string{
		{"aid", "8662"}, {"app_name", "novelread"}, {"channel", "xiaomi_8662_64"},
		{"device_id", deviceID}, {"device_platform", "android"}, {"iid", installID},
		{"os", "android"}, {"_rticket", strconv.FormatInt(time.Now().UnixMilli(), 10)},
		{"version_code", "73932"}, {"version_name", "7.3.9.32"},
	})
	target := hongguoAnonActivateBase + hongguoAnonActivatePath + "?" + query
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return
	}
	request.Header.Set("User-Agent", hongguoAnonUA)
	response, err := downloader.doPreparedCatalogRequest(request, hongguoAnonActivateTimeout, nil)
	if err != nil {
		return
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
}

// hongguoSortedQuery 按键排序并以 Go query 转义规则拼接。
func hongguoSortedQuery(pairs [][2]string) string {
	sorted := append([][2]string(nil), pairs...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i][0] < sorted[j][0] })
	parts := make([]string, 0, len(sorted))
	for _, pair := range sorted {
		parts = append(parts, url.QueryEscape(pair[0])+"="+url.QueryEscape(pair[1]))
	}
	return strings.Join(parts, "&")
}

func hongguoAnonPickID(payload map[string]any, keys ...string) string {
	for _, key := range keys {
		switch value := payload[key].(type) {
		case string:
			if value != "" {
				return value
			}
		case json.Number:
			if text := value.String(); text != "" {
				return text
			}
		}
	}
	return ""
}

func hongguoAnonValidID(value string) bool {
	if value == "" || value == "0" || len(value) > 32 {
		return false
	}
	for _, ch := range value {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return true
}

func hongguoRandomUint16() uint16 {
	buffer := make([]byte, 2)
	_, _ = rand.Read(buffer)
	return uint16(buffer[0]) | uint16(buffer[1])<<8
}
