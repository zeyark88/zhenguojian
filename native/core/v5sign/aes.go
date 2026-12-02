package v5sign

import "errors"

type aesV5 struct {
	sbox  [256]byte
	con   [4]int
	order [16]int
	keys  [12][4]byte
}

func newAesV5(key *[16]byte, ts uint32) *aesV5 {
	initialTable := [4]uint32{0xbbb5de72, 0xd4638d5b, 0x92a5f73b, 0x89f8a1c9}
	conTable := [4][4]int{
		{2, 0, 3, 1},
		{1, 3, 2, 0},
		{3, 2, 1, 0},
		{2, 3, 1, 0},
	}
	orderTable := [4][16]int{
		{0, 9, 14, 15, 4, 13, 2, 7, 8, 1, 6, 3, 12, 5, 10, 11},
		{0, 9, 14, 11, 4, 13, 2, 3, 8, 1, 6, 15, 12, 5, 10, 7},
		{0, 9, 14, 3, 4, 13, 2, 15, 8, 1, 6, 11, 12, 5, 10, 7},
		{0, 9, 14, 15, 4, 13, 2, 3, 8, 1, 6, 11, 12, 5, 10, 7},
	}

	word := int(ts & 3)
	initial := initialTable[word]
	box := &aesV5{con: conTable[word], order: orderTable[word]}
	copy(box.sbox[:], sbox[word*256:(word+1)*256])

	var expanded [48]byte
	seed := le32(initial)
	for offset := 0; offset < 4; offset++ {
		copy(expanded[offset*4:offset*4+4], seed[:])
	}
	for index := 0; index < 16; index++ {
		expanded[index] ^= key[index]
	}

	rotation := uint32(8)
	for index := 4; index < 12; index++ {
		at := 4 * (index - 1)
		a := expanded[at]
		b := expanded[at+1]
		c := expanded[at+2]
		d := expanded[at+3]
		if index&3 == 0 {
			mixed := byte(((initial >> (rotation & 24)) ^ uint32(box.sbox[b])) & 0xff)
			b = box.sbox[c]
			c = box.sbox[d]
			d = box.sbox[a]
			a = mixed
		}
		rotation += 2
		expanded[at+4] = a ^ expanded[at-12]
		expanded[at+5] = b ^ expanded[at-11]
		expanded[at+6] = c ^ expanded[at-10]
		expanded[at+7] = d ^ expanded[at-9]
	}

	for index := 0; index < 12; index++ {
		copy(box.keys[index][:], expanded[index*4:index*4+4])
	}
	return box
}

func (box *aesV5) addCon(rows *[4][4]byte, start int) {
	for row := 0; row < 4; row++ {
		for column := 0; column < 4; column++ {
			rows[row][column] ^= box.keys[start+row][box.con[column]]
		}
	}
}

func (box *aesV5) block(value *[16]byte) [16]byte {
	var rows [4][4]byte
	for row := 0; row < 4; row++ {
		copy(rows[row][:], value[row*4:row*4+4])
	}
	box.addCon(&rows, 0)

	for round := 1; round <= 2; round++ {
		for row := 0; row < 4; row++ {
			for column := 0; column < 4; column++ {
				rows[row][column] = box.sbox[rows[row][column]]
			}
		}

		previous := rows
		for row := 0; row < 4; row++ {
			rows[row] = previous[box.con[row]]
		}

		var flat [16]byte
		for row := 0; row < 4; row++ {
			copy(flat[row*4:row*4+4], rows[row][:])
		}
		for index := 0; index < 16; index++ {
			rows[index/4][index%4] = flat[box.order[index]]
		}

		if round == 1 {
			for row := 0; row < 4; row++ {
				previous := rows[row]
				for column := 0; column < 4; column++ {
					rows[row][column] = previous[box.con[column]]
				}
			}

			for column := 0; column < 4; column++ {
				sum := rows[0][column] ^ rows[1][column] ^ rows[2][column] ^ rows[3][column]
				first := rows[0][column]
				rows[0][column] ^= sum ^ xtime(rows[0][column]^rows[1][column])
				rows[1][column] ^= sum ^ xtime(rows[1][column]^rows[2][column])
				rows[2][column] ^= sum ^ xtime(rows[2][column]^rows[3][column])
				rows[3][column] ^= sum ^ xtime(rows[3][column]^first)
			}
		}

		box.addCon(&rows, round*4)
	}

	for row := 0; row < 4; row++ {
		for column := 0; column < 4; column++ {
			rows[row][column] ^= box.keys[4+row][column]
		}
	}

	var out [16]byte
	for row := 0; row < 4; row++ {
		copy(out[row*4:row*4+4], rows[row][:])
	}
	return out
}

func (box *aesV5) encrypt(source []byte, iv *[16]byte) ([]byte, error) {
	wire := [8]byte{6, 5, 3, 4, 2, 7, 1, 0}
	compact := [8]byte{1, 7, 3, 6, 2, 0, 4, 5}

	if len(source) < 248 {
		return nil, errors.New("V5 AES payload is shorter than 248 bytes")
	}

	var plain [32]byte
	for index := 0; index < 31; index++ {
		for position := 0; position < 8; position++ {
			bit := (source[index*8+position] >> wire[position]) & 1
			plain[index] |= bit << compact[position]
		}
	}
	plain[31] = 1

	var head [16]byte
	for index := 0; index < 16; index++ {
		head[index] = plain[index] ^ iv[index]
	}
	first := box.block(&head)

	var tail [16]byte
	for index := 0; index < 16; index++ {
		tail[index] = plain[16+index] ^ first[index]
	}
	second := box.block(&tail)

	var bitsBuf [32]byte
	copy(bitsBuf[:16], first[:])
	copy(bitsBuf[16:], second[:])

	out := make([]byte, len(source))
	copy(out, source)
	for index := 0; index < 31; index++ {
		for position := 0; position < 8; position++ {
			at := index*8 + position
			bit := (bitsBuf[index] >> compact[position]) & 1
			mask := byte(1) << wire[position]
			out[at] = out[at]&^mask | bit<<wire[position]
		}
	}

	result := make([]byte, 0, len(out)+1)
	result = append(result, bitsBuf[31])
	result = append(result, out...)
	return result, nil
}

func xtime(value byte) byte {
	if value&0x80 != 0 {
		return (value << 1) ^ 0x1b
	}
	return value << 1
}
