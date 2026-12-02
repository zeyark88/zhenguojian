package v5sign

import "math/bits"

func getIV(initial uint32, data []byte) uint32 {
	value := initial
	for index, b := range data {
		if index&1 == 0 {
			value = (value >> 4) ^ value ^ (value << 6) ^ uint32(b)
		} else {
			value = ^((value >> 7) ^ value ^ (uint32(b) | (value << 12)))
		}
	}
	return value
}

func branchIV(queryHash *[32]byte, bodyMD5 *[16]byte, ts uint32) uint32 {
	step := getIV(0x20230928, queryHash[:])
	step = getIV(step, bodyMD5[:])
	stamp := le32(ts)
	return getIV(step, stamp[:])
}

func sumMD5(data *[16]byte) uint32 {
	check := uint32(0x20220420)
	for index := 0; index < 12; index++ {
		shift := uint(3)
		if index&1 != 0 {
			shift = 5
		}
		temp := (check >> shift) ^ check
		if index&1 == 0 {
			check = uint32(data[index]) ^ (check << 7)
		} else {
			check = ^(uint32(data[index]) | (check << 11))
		}
		check ^= temp
	}
	return (check | 4) ^ 0x01000000
}

func hashF13V5(queryHash *[32]byte, bodyMD5 *[16]byte, ts uint32) [20]byte {
	const seed = uint32(0x9d4a97c2)
	rounds := [11]int{96, 1, 3, 4, 0, 6, 5, 2, 0, 7, 7}
	initial := [8]uint32{
		0x7aba4fc8,
		0x67166507,
		0x6403fa00,
		0x340f512f,
		984304912,
		3005047866,
		2874125293,
		2152413264,
	}

	count := seed + ts
	var table [64]uint32
	for index, value := range hashTable {
		table[index] = bits.RotateLeft32(value, -int((count+1)&255))
	}

	shift := (count + 2) & 7
	var pad [4]byte
	for index, value := range [4]uint32{0xfa, 0x45, 0x61, 0xd7} {
		pad[index] = byte((value | (value << 8)) >> shift)
	}

	data := make([]byte, 0, 64)
	data = append(data, queryHash[:]...)
	data = append(data, bodyMD5[:]...)
	stamp := le32(ts)
	data = append(data, stamp[:]...)
	data = append(data, pad[:]...)
	data = append(data, 0, 0, 0, 0, 0, 0, 0x01, 0xa0)

	words := make([]uint32, 0, 128)
	for index := 0; index < len(data); index += 4 {
		words = append(words, uint32(data[index])<<24|uint32(data[index+1])<<16|uint32(data[index+2])<<8|uint32(data[index+3]))
	}
	for index := 0; index < 112; index++ {
		x := words[index+1]
		y := words[index+14]
		value := words[index] + words[index+9] +
			(bits.RotateLeft32(x, 14) ^ bits.RotateLeft32(x, 25) ^ (x >> 3)) +
			(bits.RotateLeft32(y, 13) ^ bits.RotateLeft32(y, 15) ^ (y >> 10))
		words = append(words, value)
	}

	var start [8]uint32
	for index, value := range initial {
		start[index] = bits.RotateLeft32(value, -int(count))
	}
	state := start
	for index := 0; index < rounds[0]; index++ {
		base := seed + uint32(index)
		n1 := ((state[rounds[3]] ^ state[rounds[4]]) & state[rounds[1]]) ^ state[rounds[3]]
		x := state[rounds[1]]
		n2 := bits.RotateLeft32(x, 26) ^ bits.RotateLeft32(x, 21) ^ bits.RotateLeft32(x, 7)
		n4 := words[base&127] + n1 + n2 + table[base&63] + state[rounds[5]]
		y := state[rounds[2]]
		n5 := bits.RotateLeft32(y, 30) ^ bits.RotateLeft32(y, 19) ^ bits.RotateLeft32(y, 10)
		n6 := (y & state[rounds[6]]) | ((y | state[rounds[6]]) & state[rounds[7]])
		old := state[rounds[9]]
		last := state[7]
		copy(state[1:], state[:7])
		state[0] = last
		state[rounds[10]] = n5 + n6 + n4
		state[rounds[8]] = old + n4
	}

	var expanded [32]byte
	for index, value := range state {
		encoded := value + start[index]
		expanded[index*4] = byte(encoded >> 24)
		expanded[index*4+1] = byte(encoded >> 16)
		expanded[index*4+2] = byte(encoded >> 8)
		expanded[index*4+3] = byte(encoded)
	}

	var folded [16]byte
	for index := 0; index < 16; index++ {
		folded[index] = expanded[index] ^ expanded[index+16]
	}

	var out [20]byte
	copy(out[:16], folded[:])
	tail := le32(sumMD5(&folded) | 0x20)
	copy(out[16:], tail[:])
	return out
}

func xmxor(data []byte, key []byte) []byte {
	length := len(data)
	encoded := make([]byte, length)
	for index, value := range data {
		at := (index * 4) & 28
		d0 := uint32(key[at])
		d1 := uint32(key[at+1])
		raw := uint32(value)
		mixed := ((((raw << 4) | (raw >> 4)) & 0xff) + d0) & 0xff
		mixed = (^mixed) ^ d1
		masked := mixed & 0xff
		mixed = ((((masked << 3) | (masked >> 5)) & 0xff) + d1) & 0xff
		mixed = (mixed ^ d0) & 0xff
		encoded[length-index-1] = byte(^mixed)
	}

	last := encoded[length-1] ^ encoded[length-2]
	first := encoded[0]
	encoded[0] = (^last) + first
	encoded[1] = (encoded[0] ^ encoded[length-1] ^ 0xfe) + encoded[1]
	encoded[2] = encoded[2] + ((last - first) ^ bits.RotateLeft8(encoded[1], 3) ^ 2)

	for index := 0; index < length-4; index++ {
		temp := bits.RotateLeft8(encoded[index+2], 3) ^ encoded[index+1] ^ (byte(index) + 3)
		encoded[index+3] = (^temp) + encoded[index+3]
	}

	encoded[length-1] ^= encoded[length-2]
	var total byte
	for index := 1; index < length; index++ {
		total += encoded[index]
	}
	encoded[0] = (encoded[0] ^ encoded[1]) + total
	return encoded
}

func reverseBits8(value byte) byte {
	value = value>>4 | value<<4
	value = (value&0xcc)>>2 | (value&0x33)<<2
	value = (value&0xaa)>>1 | (value&0x55)<<1
	return value
}

func reverseBytes(data []byte) {
	for left, right := 0, len(data)-1; left < right; left, right = left+1, right-1 {
		data[left], data[right] = data[right], data[left]
	}
}
