package core

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 红果播放取流：注册匿名设备身份 + v5 签名请求。
//
// 背景（2026-10-30 实测）：红果把播放接口单独改了规则——
// `POST /novel/player/multi_video_model/v1/` 不再接受签名请求：
// 带全套签名头 + 随机合成 device_id/iid 会被**软拦截**（HTTP 200 + 0 字节）。
//
// 2026-12 起按 ch6vip/novel-sound 的四门阶梯重构：v5 门（multi_video_model/
// player/v1）与 video_model 门走本文件注册的设备身份 + v5sign 信封；
// 匿名门走 mini-reel 档案的独立身份（provider_hongguo_playback_anon.go）；
// video_tab 门是 v5 GET 形态的兜底。门调度见
// provider_hongguo_playback_routes.go 与 provider_hongguo_native_media.go。

const hongguoDeviceRegisterURL = "https://log5-applog-lf.fqnovel.com/service/2/device_register/" +
	"?tt_data=a&cronet_version=8d40f833_2026-03-03&ttnet_version=4.2.243.31-douyin&use_store_region_cookie=1"

const hongguoDeviceRegisterUA = "com.phoenix.read/74332 (Linux; U; Android 16; zh_CN; 25053RT47C; Build/BP2A.250605.031.A3)"

// ttEncrypt 固定盐（与客户端 SDK 一致，等于 novel-sound 的 TT_FIXED_STRING）。
var hongguoDeviceKDFSalt, _ = hex.DecodeString(
	"4dd4c2e6b83162090e52b3c7a6733ba41cb2462b829ab58a196b39db57177524" +
		"f49baf7f08e8d68d26a72e37c1a95a2f1f05a51892aef2949732b62a38aadd58")

var hongguoTTEncryptMagic, _ = hex.DecodeString("746305100000")

// 注册失败后的重试冷却：冷却期内复用失败结果，避免每个请求都去打上游。
const hongguoDeviceRetryCooldown = time.Minute

// hongguoPlaybackDevice 是 v5 播放门共用的注册设备身份。
type hongguoPlaybackDevice struct {
	DeviceID  string
	InstallID string
	CdID      string
	Openudid  string
}

var (
	hongguoDeviceMu       sync.Mutex
	hongguoDeviceID       string
	hongguoDeviceInstall  string
	hongguoDeviceCDID     string
	hongguoDeviceOpenudid string
	hongguoDeviceFailed   time.Time
)

// hongguoPlaybackIdentity 取（必要时先注册）匿名播放设备身份。
func (downloader *Downloader) hongguoPlaybackIdentity(ctx context.Context, refresh bool) (hongguoPlaybackDevice, error) {
	hongguoDeviceMu.Lock()
	defer hongguoDeviceMu.Unlock()
	if !refresh && hongguoDeviceID != "" && hongguoDeviceInstall != "" {
		return hongguoPlaybackDevice{
			DeviceID:  hongguoDeviceID,
			InstallID: hongguoDeviceInstall,
			CdID:      hongguoDeviceCDID,
			Openudid:  hongguoDeviceOpenudid,
		}, nil
	}
	if !refresh && !hongguoDeviceFailed.IsZero() && time.Since(hongguoDeviceFailed) < hongguoDeviceRetryCooldown {
		return hongguoPlaybackDevice{}, errors.New("红果播放身份暂不可用，请稍后重试")
	}
	device, err := downloader.registerHongguoPlaybackDevice(ctx)
	if err != nil {
		if !refresh {
			hongguoDeviceFailed = time.Now()
		}
		return hongguoPlaybackDevice{}, err
	}
	hongguoDeviceID = device.DeviceID
	hongguoDeviceInstall = device.InstallID
	hongguoDeviceCDID = device.CdID
	hongguoDeviceOpenudid = device.Openudid
	hongguoDeviceFailed = time.Time{}
	return device, nil
}

// registerHongguoPlaybackDevice 调 device_register 注册匿名设备（ttEncrypt 加密请求体）。
func (downloader *Downloader) registerHongguoPlaybackDevice(ctx context.Context) (hongguoPlaybackDevice, error) {
	now := time.Now().UnixMilli()
	cdid := hongguoRandomUUID()
	openudid := hongguoRandomHex(8)
	body := hongguoDeviceRegisterBody(now, cdid, openudid, hongguoRandomUUID())
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, hongguoDeviceRegisterURL, bytes.NewReader(body))
	if err != nil {
		return hongguoPlaybackDevice{}, err
	}
	request.Header.Set("User-Agent", hongguoDeviceRegisterUA)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "application/octet-stream;tt-data=a")
	request.Header.Set("log-encode-type", "gzip")
	request.Header.Set("x-ss-dp", "8662")
	request.Header.Set("x-ss-req-ticket", strconv.FormatInt(now, 10))
	request.Header.Set("x-vc-bdturing-sdk-version", "4.0.3.cn")
	request.Header.Set("lc", "101")
	request.Header.Set("sdk-version", "2")
	request.Header.Set("passport-sdk-version", "5051452")
	request.Header.Set("x-neptune", "-8|50:51:59:30:40:47:49:39")
	request.Header.Set("x-ss-stub", strings.ToUpper(fmt.Sprintf("%X", md5.Sum(body))))

	response, err := downloader.doPreparedCatalogRequest(request, 6*time.Second, nil)
	if err != nil {
		return hongguoPlaybackDevice{}, fmt.Errorf("红果播放身份注册失败: %w", err)
	}
	defer response.Body.Close()
	content, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return hongguoPlaybackDevice{}, fmt.Errorf("红果播放身份注册失败: %w", err)
	}
	if response.StatusCode != http.StatusOK {
		return hongguoPlaybackDevice{}, fmt.Errorf("红果播放身份注册失败: HTTP %d", response.StatusCode)
	}
	var parsed map[string]any
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.UseNumber()
	if err := decoder.Decode(&parsed); err != nil || parsed == nil {
		return hongguoPlaybackDevice{}, errors.New("红果播放身份注册返回格式异常")
	}
	deviceID := hongguoRegisterID(parsed, "device_id")
	installID := hongguoRegisterID(parsed, "install_id")
	if deviceID == "" || installID == "" {
		return hongguoPlaybackDevice{}, errors.New("红果播放身份注册未返回有效设备号")
	}
	return hongguoPlaybackDevice{DeviceID: deviceID, InstallID: installID, CdID: cdid, Openudid: openudid}, nil
}

// hongguoRegisterID 优先取 `*_str`，退回数字形式；只接受正整数形式的 ID。
func hongguoRegisterID(payload map[string]any, name string) string {
	for _, key := range []string{name + "_str", name} {
		switch value := payload[key].(type) {
		case string:
			if len(value) > 0 && hongguoNumericID.MatchString(value) && strings.ContainsAny(value, "123456789") {
				return value
			}
		case json.Number:
			if text := value.String(); hongguoNumericID.MatchString(text) && strings.ContainsAny(text, "123456789") {
				return text
			}
		}
	}
	return ""
}

// hongguoDeviceRegisterBody 构造 ttEncrypt 加密后的注册请求体。
//
// 结构：magic(6B) + random(32B) + AES-128-CBC( sha512(gzip) + gzip )
// 密钥：sha512( sha512(random) + KDF_SALT )，前 16 字节作 key、后 16 字节作 IV。
func hongguoDeviceRegisterBody(now int64, cdid, openudid, clientudid string) []byte {
	header := map[string]any{
		"display_name": "红果免费短剧", "update_version_code": 74332, "manifest_version_code": 74332,
		"app_version_minor": "7.4.3.32", "aid": 8662, "channel": "update_64", "package": "com.phoenix.read",
		"app_version": "7.4.3.32", "version_code": 74332, "sdk_version": "3.7.0-rc.34-fanqie-xiaoshuo",
		"sdk_target_version": 29, "git_hash": "3a88f4e", "os": "Android", "os_version": "16", "os_api": 36,
		"device_model": "25053RT47C", "device_brand": "Redmi", "device_manufacturer": "Redmi",
		"cpu_abi": "arm64-v8a", "release_build": "b5e187f", "density_dpi": 520, "display_density": "mdpi",
		"resolution": "1280x2772", "language": "zh", "timezone": 8, "access": "wifi", "not_request_sender": 0,
		"carrier": "CHINA MOBILE", "mcc_mnc": "46000", "rom": "eng.root.20231116.160340",
		"rom_version": "W528JS release-keys", "cdid": cdid,
		"sig_hash": "56a962410c494bbaf0b58dba20cae56f", "openudid": openudid,
		"clientudid": clientudid, "ipv6_list": []any{}, "region": "CN", "tz_name": "Asia/Shanghai",
		"tz_offset": 28800, "sim_region": "cn", "sim_serial_number": []any{}, "oaid_may_support": false,
		"req_id": hongguoRandomUUID(), "device_platform": "android",
		"custom": map[string]any{
			"account_region_src": "fallback", "account_region": "cn", "host_bit": 64,
			"dragon_device_type": "phone",
		},
		"pre_installed_channel": "", "apk_first_install_time": now, "is_system_app": 0,
		"sdk_flavor": "china", "guest_mode": 0,
	}
	plain, _ := json.Marshal(map[string]any{
		"magic_tag": "ss_app_log",
		"header":    header,
		"_gen_time": now,
	})
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	_, _ = writer.Write(plain)
	_ = writer.Close()

	random := make([]byte, 32)
	_, _ = rand.Read(random)
	return hongguoTTEncrypt(compressed.Bytes(), random)
}

// hongguoTTEncrypt 按 ttEncrypt V5 结构加密：magic + random(32B) + AES-128-CBC。
// 明文为 sha512(data) + data，PKCS7 填充；密钥 sha512(sha512(random)+固定盐)。
func hongguoTTEncrypt(data, random []byte) []byte {
	inner := sha512.Sum512(random)
	outer := sha512.New()
	outer.Write(inner[:])
	outer.Write(hongguoDeviceKDFSalt)
	derived := outer.Sum(nil)

	digest := sha512.Sum512(data)
	payload := append(digest[:], data...)
	block, err := aes.NewCipher(derived[:16])
	if err != nil {
		return nil
	}
	padding := 16 - len(payload)%16
	padded := append(append([]byte(nil), payload...), bytes.Repeat([]byte{byte(padding)}, padding)...)
	encrypted := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, derived[16:32]).CryptBlocks(encrypted, padded)

	return append(append(append([]byte(nil), hongguoTTEncryptMagic...), random...), encrypted...)
}

// hongguoTTDecryptResponse 解开 ttEncrypt V5 响应信封并解压 gzip。
func hongguoTTDecryptResponse(data []byte) ([]byte, error) {
	const minResponseLen = 38 + 64 + 16
	if len(data) < minResponseLen || !bytes.HasPrefix(data, hongguoTTEncryptMagic) || (len(data)-38)%16 != 0 {
		return nil, errors.New("红果 TTEncrypt 响应信封无效")
	}
	random := data[6:38]
	inner := sha512.Sum512(random)
	outer := sha512.New()
	outer.Write(inner[:])
	outer.Write(hongguoDeviceKDFSalt)
	derived := outer.Sum(nil)

	encrypted := data[38:]
	plain := make([]byte, len(encrypted))
	block, err := aes.NewCipher(derived[:16])
	if err != nil {
		return nil, err
	}
	cipher.NewCBCDecrypter(block, derived[16:32]).CryptBlocks(plain, encrypted)

	padding := int(plain[len(plain)-1])
	if padding < 1 || padding > 16 || padding > len(plain) {
		return nil, errors.New("红果 TTEncrypt 响应填充无效")
	}
	for _, b := range plain[len(plain)-padding:] {
		if int(b) != padding {
			return nil, errors.New("红果 TTEncrypt 响应填充无效")
		}
	}
	unpadded := plain[:len(plain)-padding]
	if len(unpadded) < 64 {
		return nil, errors.New("红果 TTEncrypt 响应负载无效")
	}
	digest := sha512.Sum512(unpadded[64:])
	if !bytes.Equal(digest[:], unpadded[:64]) {
		return nil, errors.New("红果 TTEncrypt 响应校验失败")
	}
	reader, err := gzip.NewReader(bytes.NewReader(unpadded[64:]))
	if err != nil {
		return nil, errors.New("红果 TTEncrypt 响应解压失败")
	}
	defer reader.Close()
	plainJSON, err := io.ReadAll(io.LimitReader(reader, 4<<20))
	if err != nil {
		return nil, errors.New("红果 TTEncrypt 响应解压失败")
	}
	return plainJSON, nil
}

// hongguoNormalizeGzipHeader 把 gzip 头规范成定长 10 字节零值头。
func hongguoNormalizeGzipHeader(data []byte) ([]byte, error) {
	if len(data) < 10 || data[0] != 0x1f || data[1] != 0x8b {
		return nil, errors.New("红果 TTEncrypt gzip 体无效")
	}
	out := append([]byte(nil), data...)
	copy(out[:10], []byte{0x1f, 0x8b, 8, 0, 0, 0, 0, 0, 0, 0})
	return out, nil
}

func hongguoRandomHex(size int) string {
	buffer := make([]byte, size)
	_, _ = rand.Read(buffer)
	return hex.EncodeToString(buffer)
}

func hongguoRandomUUID() string {
	buffer := make([]byte, 16)
	_, _ = rand.Read(buffer)
	buffer[6] = (buffer[6] & 0x0f) | 0x40
	buffer[8] = (buffer[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", buffer[0:4], buffer[4:6], buffer[6:8], buffer[8:10], buffer[10:16])
}

// hongguoAppBaseURL 读取当前红果 App 接口基地址。
func (downloader *Downloader) hongguoAppBaseURL() string {
	client := downloader.hongguoClient()
	client.mu.Lock()
	defer client.mu.Unlock()
	return client.baseURL
}
