package v5sign

import (
	"crypto/md5"
	"encoding/base64"
	"strconv"
	"strings"

	"duanjuapp/native/core/fqsign"
)

func anonymousMedusaToken(nonce string) string {
	if len(nonce) == 25 && strings.HasPrefix(nonce, "A") {
		return nonce
	}
	if len(nonce) >= 24 {
		return "A" + nonce[:24]
	}
	return "A" + nonce + strings.Repeat("A", 24-len(nonce))
}

func medusaValue(queryHash *[32]byte, bodyMD5 *[16]byte, ts uint32, identity Identity, state *processState, ent entropy) (string, error) {
	appIDText := strconv.Itoa(appID)
	licenseText := strconv.FormatInt(license, 10)
	f13 := hashF13V5(queryHash, bodyMD5, ts)
	flags := [8]byte{}

	device := encodeProto([]protoField{
		sintField(1, 1),
		sintField(2, 2),
		strField(3, appIDText),
		strField(4, identity.DeviceID),
		strField(5, state.nonce),
		strField(6, "!noperm!"),
		strField(12, "Asia/Shanghai,8"),
		strField(13, "zh_CN"),
		strField(22, osVersion),
		sintField(25, state.startedMs),
		strField(30, deviceType),
		strField(31, "HONOR"),
		strField(32, deviceType),
		strField(34, "HONOR"),
	})

	environment := encodeProto([]protoField{
		strField(6, "v04.10.03.04-bugfix"),
		strField(8, channel),
		bytesField(12, device),
		strField(14, versionName),
	})

	message := encodeProto([]protoField{
		bytesField(1, magic[:]),
		sintField(2, 5),
		sintField(3, int64(ent.message)),
		strField(4, appIDText),
		strField(5, identity.DeviceID),
		strField(6, licenseText),
		strField(7, versionName),
		strField(8, "v04.10.03-ml-android"),
		sintField(9, 0x040a0300),
		bytesField(10, flags[:]),
		sintField(12, int64(ts)),
		bytesField(13, f13[:]),
		bytesField(14, queryHash[:6]),
		bytesField(15, encodeProto([]protoField{
			sintField(1, 1),
			sintField(2, 1),
			sintField(3, 1),
			sintField(5, 1),
		})),
		sintField(17, int64(ts)),
		strField(20, "none"),
		sintField(21, 377),
		bytesField(23, environment),
		strField(24, runtimeJSON),
	})

	return sealMedusa(message, flags[:], queryHash, f13, ts, ent.medusaNonce, ent.packed)
}

func anonymousMedusaValue(queryHash *[32]byte, bodyMD5 *[16]byte, ts uint32, nowMs int64, identity AnonymousIdentity, state *processState, ent anonymousEntropy) (string, error) {
	flags := [8]byte{0x44, 0x80, 0, 0, 0, 0, 0, 0}
	appIDText := strconv.Itoa(appID)
	licenseText := strconv.FormatInt(license, 10)
	f13 := hashF13V5(queryHash, bodyMD5, ts)
	secToken := anonymousMedusaToken(state.nonce)

	device := encodeProto([]protoField{
		sintField(1, 1),
		sintField(2, 2),
		strField(3, appIDText),
		strField(4, identity.DeviceID),
		strField(5, secToken),
		strField(6, "!noperm!"),
		sintField(7, -888888),
		sintField(8, -888888),
		sintField(9, 3),
		sintField(10, -888888),
		strField(11, "!notset!"),
		strField(12, "Asia/Shanghai,8"),
		strField(13, "zh_CN"),
		sintField(14, 4),
		floatField(16, 0),
		floatField(17, 0),
		floatField(18, 0),
		floatField(19, 0),
		floatField(20, 0),
		floatField(21, 0),
		strField(22, osVersion),
		sintField(23, 41),
		sintField(24, 36),
		sintField(25, state.startedMs),
		sintField(26, state.startedMs),
		sintField(27, state.startedMs),
		sintField(28, nowMs),
		sintField(29, -1),
		strField(30, deviceType),
		strField(31, deviceBrand),
		strField(32, deviceType),
		strField(33, deviceType),
		strField(34, deviceBrand),
		strField(35, deviceBrand),
		strField(36, deviceBrand),
		sintField(38, 31),
	})

	env13 := encodeProto([]protoField{
		sintField(1, int64(ts)),
		sintField(2, -2),
		sintField(4, 200),
	})
	environment := encodeProto([]protoField{
		sintField(1, ent.envLaunch),
		sintField(2, 247235599),
		sintField(3, 247235596),
		sintField(5, 7),
		strField(6, "v04.10.03.04-bugfix"),
		sintField(7, ent.envPID),
		strField(8, channel),
		bytesField(12, device),
		bytesField(13, env13),
		strField(14, versionName),
	})
	nested := encodeProto([]protoField{
		sintField(1, 305),
		sintField(2, 4),
		sintField(3, 694367),
		sintField(5, 1621072674),
	})

	message := encodeProto([]protoField{
		bytesField(1, magic[:]),
		sintField(2, 5),
		sintField(3, int64(ent.message)),
		strField(4, appIDText),
		strField(5, identity.DeviceID),
		strField(6, licenseText),
		strField(7, versionName),
		strField(8, "v04.10.03-ml-android"),
		sintField(9, 0x040a0300),
		bytesField(10, flags[:]),
		sintField(12, int64(ts)),
		bytesField(13, f13[:]),
		bytesField(14, queryHash[:6]),
		bytesField(15, nested),
		strField(16, secToken),
		sintField(17, int64(ts)),
		strField(20, "none"),
		sintField(21, 312),
		bytesField(23, environment),
		strField(24, runtimeJSON),
	})

	return sealMedusa(message, flags[:], queryHash, f13, ts, ent.medusaNonce, ent.packed)
}

func sealMedusa(message []byte, flags []byte, queryHash *[32]byte, f13 [20]byte, ts uint32, medusaNonce uint32, packedNonce uint32) (string, error) {
	seedInput := make([]byte, 0, 68)
	seedInput = append(seedInput, signKey[:]...)
	nonceBytes := le32(medusaNonce)
	seedInput = append(seedInput, nonceBytes[:]...)
	seedInput = append(seedInput, signKey[:]...)
	seedHash := fqsign.Sm3Hash(seedInput)

	high := (medusaNonce >> 16) & 0xff
	seedWord := (high<<11 | (medusaNonce >> 24)) ^ (high >> 5) ^ high
	seed := le32(^seedWord)

	transformed := make([]byte, 0, len(flags)+len(message))
	transformed = append(transformed, flags...)
	transformed = append(transformed, xmxor(message, seedHash[:])...)
	reverseBytes(transformed)
	for index := range transformed {
		transformed[index] ^= seed[3-(index&3)]
	}

	check := uint32(0x18000001) | ((uint32(queryHash[0]) & 63) << 14) | ((uint32(f13[0]) & 63) << 8)
	packed := make([]byte, 0, 11+len(transformed))
	packed = append(packed, 0xca)
	packedNonceBytes := le32(packedNonce)
	packed = append(packed, packedNonceBytes[:]...)
	checkBytes := le32(check)
	packed = append(packed, checkBytes[:]...)
	packed = append(packed, transformed...)
	packed = append(packed, byte(medusaNonce>>16), byte(medusaNonce>>24))

	key := md5.Sum(signKey[:16])
	iv := md5.Sum(signKey[16:])
	encrypted, err := newAesV5(&key, ts).encrypt(packed, &iv)
	if err != nil {
		return "", err
	}

	prefix := make([]byte, 0, 20)
	five := le32(5)
	prefix = append(prefix, five[:]...)
	prefix = append(prefix, magic[:]...)
	stamp := le32(ts)
	for index := range prefix {
		prefix[index] ^= stamp[index&3]
	}

	out := make([]byte, 0, len(prefix)+4+len(encrypted))
	out = append(out, prefix...)
	out = append(out, byte(medusaNonce), byte(medusaNonce>>8), 0, 1)
	out = append(out, encrypted...)
	return base64.StdEncoding.EncodeToString(out), nil
}
