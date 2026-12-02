package core

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"duanjuapp/native/core/v5sign"
)

// 红果播放 v5 门：请求体构造与四门执行。
//
// 与 ch6vip/novel-sound 的 endpoints/video.rs 对齐：
//   - v5 门：POST /novel/player/multi_video_model/player/v1（无尾斜杠）
//   - 匿名门：同路径带尾斜杠，mini-reel 身份 + 匿名信封
//   - video_model 门：POST /novel/player/video_model/v1/（a/c 两站）
//   - video_tab 门：GET /reading/bookapi/video_tab/multi_video_model/v1/（b 站）

const (
	hongguoV5PlayerURL        = "https://api5-normal-sinfonlinea.fqnovel.com/novel/player/multi_video_model/player/v1"
	hongguoAnonymousPlayerURL = hongguoV5PlayerURL + "/"
	hongguoVideoModelPath     = "/novel/player/video_model/v1/"
	hongguoVideoTabPath       = "/reading/bookapi/video_tab/multi_video_model/v1/"
)

// hongguoPlaybackGzipJSON 序列化并 gzip 请求体（v5 门按原始 gzip 字节签名）。
func hongguoPlaybackGzipJSON(payload any) ([]byte, error) {
	plain, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	if _, err := writer.Write(plain); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return compressed.Bytes(), nil
}

var hongguoPlaybackBizParam = map[string]any{
	"detail_page_version":       0,
	"disable_digg_stat":         false,
	"disable_video_relate_book": false,
	"need_all_video_definition": true,
	"need_mp4_align":            false,
	"use_os_player":             false,
	"use_server_dns":            false,
}

// hongguoV5PlaybackBody 构造 v5 门请求体（device_level=1）。
func hongguoV5PlaybackBody(videoID string) ([]byte, error) {
	return hongguoPlaybackGzipJSON(map[string]any{
		"biz_param": func() map[string]any {
			param := map[string]any{}
			for key, value := range hongguoPlaybackBizParam {
				param[key] = value
			}
			param["device_level"] = 1
			param["video_platform"] = 1024
			return param
		}(),
		"mixed_video_id_map": map[string]any{"1004": []string{videoID}},
		"dr_scene":           "player",
	})
}

// hongguoAnonymousPlaybackBody 构造匿名门请求体（额外带 video_id 与 content_type）。
func hongguoAnonymousPlaybackBody(videoID string) ([]byte, error) {
	return hongguoPlaybackGzipJSON(map[string]any{
		"biz_param": func() map[string]any {
			param := map[string]any{}
			for key, value := range hongguoPlaybackBizParam {
				param[key] = value
			}
			param["device_level"] = 1
			param["video_platform"] = 1024
			return param
		}(),
		"dr_scene":           "player",
		"mixed_video_id_map": map[string]any{"1004": []string{videoID}},
		"video_id":           videoID,
		"content_type":       1,
	})
}

// hongguoVideoModelBody 构造 video_model 门请求体（device_level=3、source=9）。
func hongguoVideoModelBody(videoID string) ([]byte, error) {
	return hongguoPlaybackGzipJSON(map[string]any{
		"biz_param": func() map[string]any {
			param := map[string]any{}
			for key, value := range hongguoPlaybackBizParam {
				param[key] = value
			}
			param["device_level"] = 3
			param["from_video_id"] = ""
			param["source"] = 9
			param["video_platform"] = 3
			return param
		}(),
		"content_type": 1004,
		"video_id":     videoID,
	})
}

// hongguoVideoTabQuery 是 video_tab 门的 GET 参数（官方 GetVideoModelRequest）。
func hongguoVideoTabQuery(videoID string) [][2]string {
	return [][2]string{
		{"video_id", videoID},
		{"video_id_type", "0"},
		{"device_level", "1"},
		{"need_all_video_definition", "1"},
		{"need_mp4_align", "0"},
		{"use_os_player", "0"},
		{"video_platform", "1024"},
		{"source", "0"},
		{"from_video_id", ""},
	}
}

// hongguoV5Identity 把注册设备身份转成 v5 签名身份（cdid 空则回退 openudid）。
func hongguoV5Identity(device hongguoPlaybackDevice) v5sign.Identity {
	cdid := device.CdID
	if cdid == "" {
		cdid = device.Openudid
	}
	return v5sign.Identity{DeviceID: device.DeviceID, InstallID: device.InstallID, CdID: cdid}
}

// hongguoV5Send 签名并发送一次 v5 门请求（设备身份信封），返回解析后的 JSON。
func (downloader *Downloader) hongguoV5Send(ctx context.Context, base string, extra [][2]string, body []byte, identity v5sign.Identity) (map[string]any, error) {
	var signed v5sign.Request
	var err error
	if body != nil {
		signed, err = v5sign.SignPlaybackV5(base, body, identity)
	} else {
		signed, err = v5sign.SignPlaybackV5Get(base, extra, identity)
	}
	if err != nil {
		return nil, err
	}
	return downloader.hongguoV5SendRequest(ctx, signed, body)
}

// hongguoAnonV5Send 签名并发送一次匿名门请求（匿名信封）。
func (downloader *Downloader) hongguoAnonV5Send(ctx context.Context, base string, body []byte, identity v5sign.AnonymousIdentity) (map[string]any, error) {
	signed, err := v5sign.SignAnonymousPlaybackV5(base, body, identity)
	if err != nil {
		return nil, err
	}
	return downloader.hongguoV5SendRequest(ctx, signed, body)
}

// hongguoV5SendRequest 发送已签名的 v5 门请求并解析响应。
func (downloader *Downloader) hongguoV5SendRequest(ctx context.Context, signed v5sign.Request, body []byte) (map[string]any, error) {
	method := http.MethodPost
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	} else {
		method = http.MethodGet
	}
	request, err := http.NewRequestWithContext(ctx, method, signed.URL, reader)
	if err != nil {
		return nil, err
	}
	for _, header := range signed.Headers {
		request.Header.Set(header[0], header[1])
	}
	response, err := downloader.doPreparedCatalogRequest(request, 15*time.Second, nil)
	if err != nil {
		return nil, err
	}
	content, readErr := io.ReadAll(io.LimitReader(response.Body, providerMaxBodyBytes+1))
	response.Body.Close()
	if readErr != nil {
		return nil, readErr
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("红果播放接口 HTTP %d", response.StatusCode)
	}
	if len(content) == 0 {
		return nil, errHongguoEmptyBody
	}
	if len(content) > providerMaxBodyBytes {
		return nil, errors.New("红果播放接口未返回有效数据")
	}
	var parsed map[string]any
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.UseNumber()
	if err := decoder.Decode(&parsed); err != nil || parsed == nil {
		return nil, errors.New("红果播放接口返回格式异常")
	}
	if code := mapString(parsed, "code", "Code"); code != "" && code != "0" {
		return nil, fmt.Errorf("红果播放接口暂不可用（%s）", truncate(code, 20))
	}
	return parsed, nil
}

// hongguoPlaybackEntryModel 从播放门响应里取某集的 video_model。
// 官方接口有 data.<id> 与 data.video_model_data.<id> 两种形态。
func hongguoPlaybackEntryModel(parsed map[string]any, videoID string) (map[string]any, error) {
	data := nestedMap(parsed, "data")
	for _, entry := range []map[string]any{
		nestedMap(data, videoID),
		nestedMap(nestedMap(data, "video_model_data"), videoID),
	} {
		if model := hongguoVideoModel(entry["video_model"]); len(model) > 0 {
			return model, nil
		}
	}
	return nil, errors.New("红果播放接口未返回该集片源")
}

// hongguoAnonymousPlaybackModel 走匿名门取某集的 video_model。
// 空体时按节奏整身刷新一次匿名身份再试一次。
func (downloader *Downloader) hongguoAnonymousPlaybackModel(ctx context.Context, videoID string) (map[string]any, error) {
	device, err := downloader.hongguoAnonIdentity(ctx)
	if err != nil {
		return nil, err
	}
	body, err := hongguoAnonymousPlaybackBody(videoID)
	if err != nil {
		return nil, err
	}
	parsed, err := downloader.hongguoAnonV5Send(ctx, hongguoAnonymousPlayerURL, body, v5sign.AnonymousIdentity{
		DeviceID: device.DeviceID, InstallID: device.InstallID, CdID: device.CdID, Egdi: device.Egdi,
	})
	if !errors.Is(err, errHongguoEmptyBody) {
		if err != nil {
			return nil, err
		}
		return hongguoPlaybackEntryModel(parsed, videoID)
	}
	refreshed, didRefresh, refreshErr := downloader.hongguoAnonRefreshAfterEmpty(ctx, device.DeviceID)
	if refreshErr != nil {
		return nil, refreshErr
	}
	if !didRefresh {
		return nil, errHongguoEmptyBody
	}
	parsed, err = downloader.hongguoAnonV5Send(ctx, hongguoAnonymousPlayerURL, body, v5sign.AnonymousIdentity{
		DeviceID: refreshed.DeviceID, InstallID: refreshed.InstallID, CdID: refreshed.CdID, Egdi: refreshed.Egdi,
	})
	if err != nil {
		return nil, err
	}
	return hongguoPlaybackEntryModel(parsed, videoID)
}

// hongguoV5PlayerModel 走 v5 门（multi_video_model/player/v1）取 video_model。
func (downloader *Downloader) hongguoV5PlayerModel(ctx context.Context, videoID string) (map[string]any, error) {
	device, err := downloader.hongguoPlaybackIdentity(ctx, false)
	if err != nil {
		return nil, err
	}
	body, err := hongguoV5PlaybackBody(videoID)
	if err != nil {
		return nil, err
	}
	parsed, err := downloader.hongguoV5Send(ctx, hongguoV5PlayerURL, nil, body, hongguoV5Identity(device))
	if err != nil {
		return nil, err
	}
	return hongguoPlaybackEntryModel(parsed, videoID)
}

// hongguoVideoModelAt 走 video_model 门取某集的 video_model。
func (downloader *Downloader) hongguoVideoModelAt(ctx context.Context, base, videoID string) (map[string]any, error) {
	device, err := downloader.hongguoPlaybackIdentity(ctx, false)
	if err != nil {
		return nil, err
	}
	body, err := hongguoVideoModelBody(videoID)
	if err != nil {
		return nil, err
	}
	parsed, err := downloader.hongguoV5Send(ctx, base, nil, body, hongguoV5Identity(device))
	if err != nil {
		return nil, err
	}
	return hongguoPlaybackEntryModel(parsed, videoID)
}

// hongguoVideoTabModelAt 走 video_tab GET 门取某集的 video_model。
func (downloader *Downloader) hongguoVideoTabModelAt(ctx context.Context, base, videoID string) (map[string]any, error) {
	device, err := downloader.hongguoPlaybackIdentity(ctx, false)
	if err != nil {
		return nil, err
	}
	parsed, err := downloader.hongguoV5Send(ctx, base, hongguoVideoTabQuery(videoID), nil, hongguoV5Identity(device))
	if err != nil {
		return nil, err
	}
	return hongguoPlaybackEntryModel(parsed, videoID)
}

// hongguoPlaybackRouteModel 按门分发取流。
func (downloader *Downloader) hongguoPlaybackRouteModel(ctx context.Context, videoID string, route hongguoPlaybackRoute) (map[string]any, error) {
	switch route.door {
	case hongguoPlaybackAnonymous:
		return downloader.hongguoAnonymousPlaybackModel(ctx, videoID)
	case hongguoPlaybackV5:
		return downloader.hongguoV5PlayerModel(ctx, videoID)
	case hongguoPlaybackModel:
		return downloader.hongguoVideoModelAt(ctx, strings.TrimRight(route.host(), "/")+hongguoVideoModelPath, videoID)
	case hongguoPlaybackTab:
		return downloader.hongguoVideoTabModelAt(ctx, strings.TrimRight(route.host(), "/")+hongguoVideoTabPath, videoID)
	}
	return nil, errors.New("红果播放门未知")
}
