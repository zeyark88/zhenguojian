package core

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"reflect"
	"testing"
)

func hongguoUngzip(t *testing.T, data []byte) []byte {
	t.Helper()
	reader, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("gzip 解压失败: %v", err)
	}
	defer reader.Close()
	plain, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("gzip 解压失败: %v", err)
	}
	return plain
}

func hongguoDecodeBody(t *testing.T, data []byte) map[string]any {
	t.Helper()
	var parsed map[string]any
	decoder := json.NewDecoder(bytes.NewReader(hongguoUngzip(t, data)))
	decoder.UseNumber()
	if err := decoder.Decode(&parsed); err != nil {
		t.Fatalf("请求体应为 JSON: %v", err)
	}
	return parsed
}

func hongguoBizParam(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	param, ok := body["biz_param"].(map[string]any)
	if !ok {
		t.Fatal("请求体应带 biz_param")
	}
	return param
}

func TestHongguoV5PlaybackBodyMatchesOfficialShape(t *testing.T) {
	body, err := hongguoV5PlaybackBody("7412345678901234567")
	if err != nil {
		t.Fatalf("构造 v5 门请求体失败: %v", err)
	}
	parsed := hongguoDecodeBody(t, body)
	param := hongguoBizParam(t, parsed)
	if param["device_level"] != json.Number("1") {
		t.Fatalf("v5 门 device_level 应为 1，实际 %v", param["device_level"])
	}
	if param["video_platform"] != json.Number("1024") {
		t.Fatalf("v5 门 video_platform 应为 1024，实际 %v", param["video_platform"])
	}
	if param["need_all_video_definition"] != true || param["use_os_player"] != false {
		t.Fatal("v5 门应保留官方 biz_param 基础字段")
	}
	if parsed["dr_scene"] != "player" {
		t.Fatalf("v5 门应带 dr_scene=player，实际 %v", parsed["dr_scene"])
	}
	idMap, ok := parsed["mixed_video_id_map"].(map[string]any)
	if !ok {
		t.Fatal("v5 门应带 mixed_video_id_map")
	}
	if !reflect.DeepEqual(idMap["1004"], []any{"7412345678901234567"}) {
		t.Fatalf("mixed_video_id_map.1004 应仅含该集，实际 %v", idMap["1004"])
	}
}

func TestHongguoAnonymousPlaybackBodyCarriesVideoIDAndContentType(t *testing.T) {
	body, err := hongguoAnonymousPlaybackBody("7412345678901234567")
	if err != nil {
		t.Fatalf("构造匿名门请求体失败: %v", err)
	}
	parsed := hongguoDecodeBody(t, body)
	if parsed["video_id"] != "7412345678901234567" {
		t.Fatalf("匿名门应带 video_id，实际 %v", parsed["video_id"])
	}
	if parsed["content_type"] != json.Number("1") {
		t.Fatalf("匿名门 content_type 应为 1，实际 %v", parsed["content_type"])
	}
	if hongguoBizParam(t, parsed)["device_level"] != json.Number("1") {
		t.Fatal("匿名门 device_level 应为 1")
	}
}

func TestHongguoVideoModelBodyUsesOfficialSingleEpisodePayload(t *testing.T) {
	body, err := hongguoVideoModelBody("7412345678901234567")
	if err != nil {
		t.Fatalf("构造 video_model 门请求体失败: %v", err)
	}
	parsed := hongguoDecodeBody(t, body)
	param := hongguoBizParam(t, parsed)
	if param["device_level"] != json.Number("3") {
		t.Fatalf("video_model 门 device_level 应为 3，实际 %v", param["device_level"])
	}
	if param["source"] != json.Number("9") {
		t.Fatalf("video_model 门 source 应为 9，实际 %v", param["source"])
	}
	if param["video_platform"] != json.Number("3") {
		t.Fatalf("video_model 门 video_platform 应为 3，实际 %v", param["video_platform"])
	}
	if param["from_video_id"] != "" {
		t.Fatalf("video_model 门 from_video_id 应为空串，实际 %v", param["from_video_id"])
	}
	if parsed["content_type"] != json.Number("1004") {
		t.Fatalf("video_model 门 content_type 应为 1004，实际 %v", parsed["content_type"])
	}
	if parsed["video_id"] != "7412345678901234567" {
		t.Fatalf("video_model 门应带 video_id，实际 %v", parsed["video_id"])
	}
}

func TestHongguoVideoTabQueryMatchesOfficialParameters(t *testing.T) {
	query := hongguoVideoTabQuery("7412345678901234567")
	expected := [][2]string{
		{"video_id", "7412345678901234567"},
		{"video_id_type", "0"},
		{"device_level", "1"},
		{"need_all_video_definition", "1"},
		{"need_mp4_align", "0"},
		{"use_os_player", "0"},
		{"video_platform", "1024"},
		{"source", "0"},
		{"from_video_id", ""},
	}
	if !reflect.DeepEqual(query, expected) {
		t.Fatalf("video_tab GET 参数与官方不一致：%v", query)
	}
}

func TestHongguoPlaybackEntryModelWalksBothEnvelopeShapes(t *testing.T) {
	model := `{"video_list":{"720p":{"main_url":"aHR0cHM6Ly9leGFtcGxlLmNvbS92Lm1wNA=="}}}`
	playerShape := map[string]any{
		"data": map[string]any{
			"7412345678901234567": map[string]any{"video_model": model},
		},
	}
	if parsed, err := hongguoPlaybackEntryModel(playerShape, "7412345678901234567"); err != nil || parsed["video_list"] == nil {
		t.Fatalf("应识别 data.<id> 形态：%v %v", parsed, err)
	}
	tabShape := map[string]any{
		"data": map[string]any{
			"video_model_data": map[string]any{
				"7412345678901234567": map[string]any{"video_model": model},
			},
		},
	}
	if parsed, err := hongguoPlaybackEntryModel(tabShape, "7412345678901234567"); err != nil || parsed["video_list"] == nil {
		t.Fatalf("应识别 data.video_model_data.<id> 形态：%v %v", parsed, err)
	}
	if _, err := hongguoPlaybackEntryModel(map[string]any{"data": map[string]any{}}, "7412345678901234567"); err == nil {
		t.Fatal("没有片源时应报错")
	}
}

func TestHongguoV5IdentityFallsBackToOpenudid(t *testing.T) {
	identity := hongguoV5Identity(hongguoPlaybackDevice{
		DeviceID: "1234567890", InstallID: "987654321", CdID: "", Openudid: "openudid-x",
	})
	if identity.CdID != "openudid-x" {
		t.Fatalf("cdid 为空时应回退 openudid，实际 %s", identity.CdID)
	}
	if identity := hongguoV5Identity(hongguoPlaybackDevice{DeviceID: "1", InstallID: "2", CdID: "cdid-x"}); identity.CdID != "cdid-x" {
		t.Fatalf("有 cdid 时不应回退，实际 %s", identity.CdID)
	}
}

func TestHongguoTTEncryptRoundTripThroughRegisterEnvelope(t *testing.T) {
	plain := []byte(`{"magic_tag":"ss_app_log","header":{"aid":8662},"_gen_time":1700000000000}`)
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	if _, err := writer.Write(plain); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	normalized, err := hongguoNormalizeGzipHeader(compressed.Bytes())
	if err != nil {
		t.Fatalf("gzip 头规范化失败: %v", err)
	}
	if !bytes.Equal(normalized[:10], []byte{0x1f, 0x8b, 8, 0, 0, 0, 0, 0, 0, 0}) {
		t.Fatal("gzip 头应为定长 10 字节零值头")
	}
	encrypted := hongguoTTEncrypt(normalized, bytes.Repeat([]byte{7}, 32))
	if !bytes.HasPrefix(encrypted, hongguoTTEncryptMagic) {
		t.Fatal("密文应以 ttEncrypt magic 开头")
	}
	decrypted, err := hongguoTTDecryptResponse(encrypted)
	if err != nil {
		t.Fatalf("ttEncrypt 解密失败: %v", err)
	}
	if !bytes.Equal(decrypted, plain) {
		t.Fatalf("解密结果应等于原始 JSON：%s", decrypted)
	}
}

func TestHongguoTTDecryptRejectsTamperedEnvelope(t *testing.T) {
	plain := []byte(`{}`)
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	_, _ = writer.Write(plain)
	_ = writer.Close()
	encrypted := hongguoTTEncrypt(compressed.Bytes(), bytes.Repeat([]byte{9}, 32))
	encrypted[len(encrypted)-1] ^= 0xff
	if _, err := hongguoTTDecryptResponse(encrypted); err == nil {
		t.Fatal("篡改后的密文不应通过校验")
	}
}

func TestHongguoSortedQuerySortsByEscapedKey(t *testing.T) {
	query := hongguoSortedQuery([][2]string{
		{"_rticket", "1700000000000"},
		{"aid", "8662"},
		{"resolution", "1200*2670"},
	})
	expected := "_rticket=1700000000000&aid=8662&resolution=1200%2A2670"
	if query != expected {
		t.Fatalf("排序与转义不符：%s", query)
	}
}
