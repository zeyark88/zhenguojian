package v5sign

import (
	"crypto/md5"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"duanjuapp/native/core/fqsign"
)

const (
	appID               = 8662
	license             = 646637794
	versionCode         = "74332"
	versionName         = "7.4.3.32"
	channel             = "vivo_8662_64"
	deviceType          = "PGT-AN10"
	osVersion           = "12"
	deviceBrand         = "HONOR"
	osAPI               = "31"
	resolution          = "1312*2848"
	dpi                 = "480"
	anonymousResolution = "1920*1080"
	anonymousDPI        = "280"
	anonymousROMVersion = "V417IR+release-keys"
	userAgent           = "com.phoenix.read/73932 (Linux; U; Android 12; zh_CN_#Hans; PGT-AN10; Build/V417IR;tt-ok/3.12.13.20)"
	runtimeJSON         = `{"cmr":16777216,"cmr2":16777216,"un_h":11,"vpn":0,"kd":0,"dyn":"","do":1,"tk":true}`
)

var (
	magic = [16]byte{
		0x2d, 0x4b, 0x4f, 0xca, 0x49, 0x75, 0x0d, 0x43,
		0x3f, 0xb5, 0xae, 0x2c, 0x22, 0x6d, 0xcc, 0x56,
	}
	signKey = [32]byte{
		0xb2, 0x3c, 0x2a, 0x47, 0x0a, 0x20, 0xd1, 0x05, 0xdc, 0x3f, 0x8c, 0x44, 0x38, 0xf8, 0x27, 0x2e,
		0xd4, 0x6d, 0x6c, 0x89, 0xff, 0xdc, 0xde, 0xdd, 0x51, 0x08, 0x69, 0x8d, 0x26, 0xe9, 0x48, 0x9d,
	}
)

type Identity struct {
	DeviceID  string
	InstallID string
	CdID      string
}

type AnonymousIdentity struct {
	DeviceID  string
	InstallID string
	CdID      string
	Egdi      string
}

type Request struct {
	URL     string
	Headers [][2]string
}

type processState struct {
	nonce     string
	startedMs int64
}

var (
	processStateOnce  sync.Once
	processStateValue processState
)

func processStateAt(nowMs int64) *processState {
	processStateOnce.Do(func() {
		raw := make([]byte, 18)
		_, _ = rand.Read(raw)
		processStateValue = processState{
			nonce:     base64.RawURLEncoding.EncodeToString(raw),
			startedMs: nowMs,
		}
	})
	return &processStateValue
}

type entropy struct {
	helios      uint32
	medusaNonce uint32
	packed      uint32
	message     uint32
}

type anonymousEntropy struct {
	gorgon      uint16
	helios      uint32
	envLaunch   int64
	envPID      int64
	message     uint32
	medusaNonce uint32
	packed      uint32
}

func randomUint32() uint32 {
	var buf [4]byte
	_, _ = rand.Read(buf[:])
	return uint32(buf[0]) | uint32(buf[1])<<8 | uint32(buf[2])<<16 | uint32(buf[3])<<24
}

func randomUint16() uint16 {
	var buf [2]byte
	_, _ = rand.Read(buf[:])
	return uint16(buf[0]) | uint16(buf[1])<<8
}

func newEntropy() entropy {
	return entropy{
		helios:      randomUint32(),
		medusaNonce: randomUint32(),
		packed:      randomUint32(),
		message:     randomUint32(),
	}
}

func newAnonymousEntropy() anonymousEntropy {
	return anonymousEntropy{
		gorgon:      randomUint16(),
		helios:      randomUint32(),
		envLaunch:   int64(randomUint32()%21) + 100,
		envPID:      int64(randomUint32()%2000) + 10001,
		message:     randomUint32(),
		medusaNonce: randomUint32(),
		packed:      randomUint32(),
	}
}

func helios(ts uint32, random uint32) string {
	salt := le32(random)
	return fqsign.LadonEncrypt(int64(ts), license, appID, salt[:])
}

const hexUpper = "0123456789ABCDEF"

func encodeComponent(value string) string {
	var out strings.Builder
	out.Grow(len(value))
	for index := 0; index < len(value); index++ {
		ch := value[index]
		switch {
		case ch >= 'A' && ch <= 'Z',
			ch >= 'a' && ch <= 'z',
			ch >= '0' && ch <= '9',
			ch == '-', ch == '_', ch == '.', ch == '*', ch == '~':
			out.WriteByte(ch)
		default:
			out.WriteByte('%')
			out.WriteByte(hexUpper[ch>>4])
			out.WriteByte(hexUpper[ch&0x0f])
		}
	}
	return out.String()
}

func pushQueryPair(out *strings.Builder, key string, value string) {
	if out.Len() > 0 {
		out.WriteByte('&')
	}
	out.WriteString(encodeComponent(key))
	out.WriteByte('=')
	out.WriteString(encodeComponent(value))
}

func playbackQuery(identity Identity, ticket int64, appIDText string, extra [][2]string) string {
	pairs := [][2]string{
		{"aid", appIDText},
		{"app_name", "novelread"},
		{"version_code", versionCode},
		{"version_name", versionName},
		{"channel", channel},
		{"device_platform", "android"},
		{"device_type", deviceType},
		{"os_version", osVersion},
		{"update_version_code", versionCode},
		{"iid", identity.InstallID},
		{"cdid", identity.CdID},
		{"device_id", identity.DeviceID},
		{"ac", "wifi"},
		{"os", "android"},
		{"ssmix", "a"},
		{"device_brand", deviceBrand},
		{"language", "zh"},
		{"os_api", osAPI},
		{"manifest_version_code", versionCode},
		{"resolution", resolution},
		{"dpi", dpi},
		{"host_abi", "arm64-v8a"},
		{"dragon_device_type", "phone"},
		{"pv_player", versionCode},
		{"compliance_status", "0"},
		{"need_personal_recommend", "1"},
		{"player_so_load", "1"},
		{"is_android_pad_screen", "0"},
	}
	var out strings.Builder
	for _, pair := range pairs {
		pushQueryPair(&out, pair[0], pair[1])
	}
	for _, pair := range extra {
		pushQueryPair(&out, pair[0], pair[1])
	}
	out.WriteString("&_rticket=")
	out.WriteString(strconv.FormatInt(ticket, 10))
	return out.String()
}

func anonymousPlaybackQuery(identity AnonymousIdentity, ticket int64) string {
	text := strconv.FormatInt(ticket, 10)
	pairs := [][2]string{
		{"device_platform", "android"},
		{"os", "android"},
		{"ssmix", "a"},
		{"_rticket", text},
		{"cdid", identity.CdID},
		{"channel", channel},
		{"aid", "8662"},
		{"app_name", "novelread"},
		{"version_code", versionCode},
		{"version_name", versionName},
		{"manifest_version_code", versionCode},
		{"update_version_code", versionCode},
		{"resolution", anonymousResolution},
		{"dpi", anonymousDPI},
		{"device_type", deviceType},
		{"device_brand", deviceBrand},
		{"language", "zh"},
		{"os_api", osAPI},
		{"os_version", osVersion},
		{"ac", "wifi"},
		{"host_abi", "arm64-v8a"},
		{"dragon_device_type", "phone"},
		{"pv_player", versionCode},
		{"compliance_status", "0"},
		{"need_personal_recommend", "1"},
		{"player_so_load", "1"},
		{"is_android_pad_screen", "0"},
		{"rom_version", anonymousROMVersion},
		{"iid", identity.InstallID},
		{"device_id", identity.DeviceID},
	}
	var out strings.Builder
	for _, pair := range pairs {
		pushQueryPair(&out, pair[0], pair[1])
	}
	if identity.Egdi != "" {
		pushQueryPair(&out, "klink_egdi", identity.Egdi)
	}
	return out.String()
}

func validateBase(base string) error {
	if base == "" {
		return errors.New("V5 playback base URL is empty")
	}
	if strings.ContainsAny(base, "?#") {
		return errors.New("V5 playback base URL must not contain a query or fragment")
	}
	return nil
}

func SignPlaybackV5(base string, compressedBody []byte, identity Identity) (Request, error) {
	return signV5Request(base, nil, &compressedBody, identity)
}

func SignPlaybackV5Get(base string, extra [][2]string, identity Identity) (Request, error) {
	return signV5Request(base, extra, nil, identity)
}

func signV5Request(base string, extra [][2]string, body *[]byte, identity Identity) (Request, error) {
	if err := validateBase(base); err != nil {
		return Request{}, err
	}
	if identity.DeviceID == "" || identity.InstallID == "" || identity.CdID == "" {
		return Request{}, errors.New("V5 playback identity is incomplete")
	}

	nowMs := time.Now().UnixMilli()
	ts := uint32(nowMs / 1000)
	var bodyMD5 [16]byte
	if body != nil {
		bodyMD5 = md5.Sum(*body)
	} else {
		bodyMD5 = md5.Sum([]byte{})
	}
	state := processStateAt(nowMs)
	appIDText := strconv.Itoa(appID)

	for offset := int64(0); offset < 1024; offset++ {
		ticket := nowMs + offset
		query := playbackQuery(identity, ticket, appIDText, extra)
		queryHash := fqsign.Sm3Hash([]byte(query))
		if branchIV(&queryHash, &bodyMD5, ts)&15 != 12 {
			continue
		}

		ent := newEntropy()
		medusaText, err := medusaValue(&queryHash, &bodyMD5, ts, identity, state, ent)
		if err != nil {
			return Request{}, err
		}

		req := Request{URL: base + "?" + query}
		req.Headers = append(req.Headers,
			[2]string{"x-khronos", strconv.FormatUint(uint64(ts), 10)},
			[2]string{"x-helios", helios(ts, ent.helios)},
			[2]string{"x-medusa", medusaText},
			[2]string{"User-Agent", userAgent},
			[2]string{"Accept", "application/json"},
		)
		if body != nil {
			req.Headers = append(req.Headers,
				[2]string{"Content-Type", "application/json; charset=utf-8"},
				[2]string{"Content-Encoding", "gzip"},
				[2]string{"x-ss-stub", strings.ToUpper(hex.EncodeToString(bodyMD5[:]))},
			)
		}
		return req, nil
	}

	return Request{}, errors.New("V5 playback signing could not find the branch-12 ticket")
}

func SignAnonymousPlaybackV5(base string, compressedBody []byte, identity AnonymousIdentity) (Request, error) {
	if err := validateBase(base); err != nil {
		return Request{}, errors.New("anonymous " + err.Error())
	}
	if identity.DeviceID == "" || identity.InstallID == "" || identity.CdID == "" {
		return Request{}, errors.New("anonymous V5 playback identity is incomplete")
	}

	nowMs := time.Now().UnixMilli()
	ts := uint32(nowMs / 1000)
	bodyMD5 := md5.Sum(compressedBody)
	state := processStateAt(nowMs)

	tsText := strconv.FormatUint(uint64(ts), 10)
	stampLE := le32(ts)
	argus := base64.StdEncoding.EncodeToString(stampLE[:])
	stampBE := be32(ts)
	ladon := base64.StdEncoding.EncodeToString(stampBE[:])
	stub := strings.ToUpper(hex.EncodeToString(bodyMD5[:]))

	for offset := int64(0); offset < 1024; offset++ {
		ticket := nowMs + offset
		query := anonymousPlaybackQuery(identity, ticket)
		queryHash := fqsign.Sm3Hash([]byte(query))
		if branchIV(&queryHash, &bodyMD5, ts)&15 != 12 {
			continue
		}

		ent := newAnonymousEntropy()
		medusaText, err := anonymousMedusaValue(&queryHash, &bodyMD5, ts, nowMs, identity, state, ent)
		if err != nil {
			return Request{}, err
		}

		return Request{
			URL: base + "?" + query,
			Headers: [][2]string{
				{"x-khronos", tsText},
				{"x-gorgon", generateV5Gorgon(query, compressedBody, ts, ent.gorgon)},
				{"x-argus", argus},
				{"x-ladon", ladon},
				{"x-helios", helios(ts, ent.helios)},
				{"x-medusa", medusaText},
				{"x-xs-from-web", "0"},
				{"x-ss-stub", stub},
				{"Content-Type", "application/json; charset=utf-8"},
				{"Content-Encoding", "gzip"},
				{"User-Agent", userAgent},
				{"Accept", "application/json"},
			},
		}, nil
	}

	return Request{}, errors.New("anonymous V5 playback signing could not find the branch-12 ticket")
}
