package v5sign

import (
	"crypto/md5"
	"encoding/hex"
	"math/bits"
)

// Gorgon 对外暴露 v5 gorgon 计算，供设备注册等非播放请求复用。
func Gorgon(query string, body []byte, ts uint32, nonce uint16) string {
	return generateV5Gorgon(query, body, ts, nonce)
}

func generateV5Gorgon(query string, body []byte, ts uint32, nonce uint16) string {
	data := make([]byte, 0, 20)
	queryHash := md5.Sum([]byte(query))
	bodyHash := md5.Sum(body)
	data = append(data, queryHash[:4]...)
	data = append(data, bodyHash[:4]...)
	data = append(data, 0, 0, 0, 0)
	magicWord := le32(67503104)
	data = append(data, magicWord[:]...)
	stamp := be32(ts)
	data = append(data, stamp[:]...)

	key := [8]byte{0x4a, 0x40, 0x16, byte(nonce >> 8), 0x47, 0x6c, 1, byte(nonce)}
	var table [256]byte
	for index := 0; index < 256; index++ {
		table[index] = byte(index)
	}
	j := 0
	for index := 0; index < 256; index++ {
		j = (j + int(table[index]) + int(key[index%8])) & 255
		table[index] = table[j]
	}

	j = 0
	for index := 0; index < len(data); index++ {
		j = (j + int(table[index+1])) & 255
		value := table[j]
		table[index+1] = value
		data[index] ^= table[(int(value)*2)&255]
	}

	for index := 0; index < len(data); index++ {
		rotated := bits.RotateLeft8(data[index], 4)
		next := data[0]
		if index+1 < len(data) {
			next = data[index+1]
		}
		data[index] = ^(reverseBits8(next^rotated) ^ 20)
	}

	out := "8404" + hex.EncodeToString([]byte{byte(nonce), byte(nonce >> 8), 0x40, 0x01})
	return out + hex.EncodeToString(data)
}
