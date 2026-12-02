package v5sign

import (
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"duanjuapp/native/core/fqsign"
)

func TestPlaybackQueryCarriesOfficialDeviceBagInOrder(t *testing.T) {
	query := playbackQuery(Identity{DeviceID: "dev-1", InstallID: "iid-2", CdID: "cdid-3"}, 1700000000000, "8662", nil)
	want := "aid=8662" +
		"&app_name=novelread" +
		"&version_code=74332" +
		"&version_name=7.4.3.32" +
		"&channel=vivo_8662_64" +
		"&device_platform=android" +
		"&device_type=PGT-AN10" +
		"&os_version=12" +
		"&update_version_code=74332" +
		"&iid=iid-2" +
		"&cdid=cdid-3" +
		"&device_id=dev-1" +
		"&ac=wifi" +
		"&os=android" +
		"&ssmix=a" +
		"&device_brand=HONOR" +
		"&language=zh" +
		"&os_api=31" +
		"&manifest_version_code=74332" +
		"&resolution=1312*2848" +
		"&dpi=480" +
		"&host_abi=arm64-v8a" +
		"&dragon_device_type=phone" +
		"&pv_player=74332" +
		"&compliance_status=0" +
		"&need_personal_recommend=1" +
		"&player_so_load=1" +
		"&is_android_pad_screen=0" +
		"&_rticket=1700000000000"
	if query != want {
		t.Fatalf("playback query mismatch\n got: %s\nwant: %s", query, want)
	}
}

func TestDoorSpecificFieldsSitBetweenBagAndTicket(t *testing.T) {
	query := playbackQuery(Identity{DeviceID: "dev-1", InstallID: "iid-2", CdID: "cdid-3"}, 1700000000000, "8662", [][2]string{{"video_id", "vid-9"}})
	if !strings.Contains(query, "&is_android_pad_screen=0&video_id=vid-9&_rticket=") {
		t.Fatalf("door field misplaced: %s", query)
	}
}

func TestAnonymousQueryMatchesReferenceVector(t *testing.T) {
	query := anonymousPlaybackQuery(AnonymousIdentity{DeviceID: "1234567890", InstallID: "install-test", CdID: "cdid-test", Egdi: "egdi-test"}, 1700000000000)
	if !strings.HasPrefix(query, "device_platform=android&os=android&ssmix=a&_rticket=1700000000000&cdid=cdid-test&channel=vivo_8662_64&aid=8662&app_name=novelread") {
		t.Fatalf("anonymous prefix mismatch: %s", query)
	}
	digest := sha256.Sum256([]byte(query))
	if got := hex.EncodeToString(digest[:]); got != "8aa5299b13ca4f08159a1b96f15baff67c59a094f1526d5f2082c2e1d808bae8" {
		t.Fatalf("anonymous query digest = %s", got)
	}
}

func TestAnonymousGorgonMatchesReferenceVector(t *testing.T) {
	query := anonymousPlaybackQuery(AnonymousIdentity{DeviceID: "1234567890", InstallID: "install-test", CdID: "cdid-test", Egdi: "egdi-test"}, 1700000000000)
	got := generateV5Gorgon(query, []byte("fixture-gzip-body"), 1700000000, 0x1234)
	if want := "840434124001185d1e30dc93eebe1364e71df6105a46126993f2"; got != want {
		t.Fatalf("gorgon = %s\nwant: %s", got, want)
	}
}

func TestHeliosMatchesReferenceVector(t *testing.T) {
	digest := sha256.Sum256([]byte(helios(1700000000, 0x11223344)))
	if got := hex.EncodeToString(digest[:]); got != "ec80528b33a651318025292ef6969bb841634eb142ebe5679b6ad562baa2ae76" {
		t.Fatalf("helios digest = %s", got)
	}
}

func TestAnonymousMedusaMatchesReferenceVector(t *testing.T) {
	identity := AnonymousIdentity{DeviceID: "1234567890", InstallID: "install-test", CdID: "cdid-test", Egdi: "egdi-test"}
	query := anonymousPlaybackQuery(identity, 1700000000000)
	queryHash := fqsign.Sm3Hash([]byte(query))
	bodyHash := md5.Sum([]byte("fixture-gzip-body"))
	state := &processState{nonce: "AAAAAAAAAAAAAAAAAAAAAAAA", startedMs: 1700000000000}
	ent := anonymousEntropy{
		gorgon:      0x1234,
		helios:      0x11223344,
		envLaunch:   105,
		envPID:      10124,
		message:     0x55667788,
		medusaNonce: 0x99aabbcc,
		packed:      0xddeeff00,
	}
	got, err := anonymousMedusaValue(&queryHash, &bodyHash, 1700000000, 1700000000000, identity, state, ent)
	if err != nil {
		t.Fatalf("anonymous medusa: %v", err)
	}
	digest := sha256.Sum256([]byte(got))
	if hex.EncodeToString(digest[:]) != "1dcbde6e6b80b7270d7276a129fc88ff71596f478549e0b5f09893a19c8ae35d" {
		t.Fatalf("anonymous medusa digest = %s", hex.EncodeToString(digest[:]))
	}
}

func TestIncompleteIdentityIsRefused(t *testing.T) {
	cases := []Identity{
		{DeviceID: "", InstallID: "iid-2", CdID: "cdid-3"},
		{DeviceID: "dev-1", InstallID: "", CdID: "cdid-3"},
		{DeviceID: "dev-1", InstallID: "iid-2", CdID: ""},
	}
	for _, identity := range cases {
		_, err := SignPlaybackV5("https://example.invalid/player", []byte("{}"), identity)
		if err == nil || !strings.Contains(err.Error(), "incomplete") {
			t.Fatalf("incomplete identity accepted: %v", err)
		}
	}
}

func TestSignedPlaybackPinsBranchTwelve(t *testing.T) {
	base := "https://example.invalid/novel/player/multi_video_model/player/v1"
	body := []byte(`{"fixture":true}`)
	identity := Identity{DeviceID: "dev-1", InstallID: "iid-2", CdID: "cdid-3"}

	signed, err := SignPlaybackV5(base, body, identity)
	if err != nil {
		t.Fatalf("POST signature: %v", err)
	}
	if !strings.HasPrefix(signed.URL, base+"?") {
		t.Fatalf("POST url = %s", signed.URL)
	}
	query := strings.SplitN(signed.URL, "?", 2)[1]
	bodyHash := md5.Sum(body)
	if qh := fqsign.Sm3Hash([]byte(query)); branchIV(&qh, &bodyHash, headerTimestamp(t, signed))&15 != 12 {
		t.Fatalf("POST query is not branch 12")
	}
	stubHash := mustMD5(body)
	if headerValue(signed, "x-ss-stub") != strings.ToUpper(hex.EncodeToString(stubHash[:])) {
		t.Fatalf("POST x-ss-stub mismatch")
	}

	getSigned, err := SignPlaybackV5Get(base, [][2]string{{"video_id", "vid-9"}}, identity)
	if err != nil {
		t.Fatalf("GET signature: %v", err)
	}
	getQuery := strings.SplitN(getSigned.URL, "?", 2)[1]
	emptyHash := md5.Sum(nil)
	if qh := fqsign.Sm3Hash([]byte(getQuery)); branchIV(&qh, &emptyHash, headerTimestamp(t, getSigned))&15 != 12 {
		t.Fatalf("GET query is not branch 12")
	}
	for _, name := range []string{"Content-Type", "Content-Encoding", "x-ss-stub"} {
		if headerValue(getSigned, name) != "" {
			t.Fatalf("GET must not carry %s", name)
		}
	}
}

func TestAnonymousPlaybackCarriesFullHeaderBag(t *testing.T) {
	base := "https://example.invalid/novel/player/multi_video_model/player/v1/"
	identity := AnonymousIdentity{DeviceID: "1234567890", InstallID: "install-test", CdID: "cdid-test", Egdi: "egdi-test"}
	signed, err := SignAnonymousPlaybackV5(base, []byte("fixture-gzip-body"), identity)
	if err != nil {
		t.Fatalf("anonymous signature: %v", err)
	}
	for _, name := range []string{"x-khronos", "x-gorgon", "x-argus", "x-ladon", "x-helios", "x-medusa", "x-xs-from-web", "x-ss-stub", "Content-Encoding"} {
		if headerValue(signed, name) == "" {
			t.Fatalf("missing header %s", name)
		}
	}
	query := strings.SplitN(signed.URL, "?", 2)[1]
	fixtureHash := md5.Sum([]byte("fixture-gzip-body"))
	if qh := fqsign.Sm3Hash([]byte(query)); branchIV(&qh, &fixtureHash, headerTimestamp(t, signed))&15 != 12 {
		t.Fatalf("anonymous query is not branch 12")
	}
}

func mustMD5(data []byte) [16]byte { return md5.Sum(data) }

func headerValue(req Request, name string) string {
	for _, pair := range req.Headers {
		if strings.EqualFold(pair[0], name) {
			return pair[1]
		}
	}
	return ""
}

func headerTimestamp(t *testing.T, req Request) uint32 {
	t.Helper()
	value := headerValue(req, "x-khronos")
	if value == "" {
		t.Fatalf("missing x-khronos")
	}
	var parsed uint64
	for index := 0; index < len(value); index++ {
		if value[index] < '0' || value[index] > '9' {
			t.Fatalf("x-khronos is not numeric: %s", value)
		}
		parsed = parsed*10 + uint64(value[index]-'0')
	}
	return uint32(parsed)
}
