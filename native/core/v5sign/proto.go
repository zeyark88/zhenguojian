package v5sign

import "math"

type fieldKind uint8

const (
	kindSint fieldKind = iota
	kindBytes
	kindFloat
)

type protoField struct {
	tag  uint32
	kind fieldKind
	num  int64
	f32  float32
	raw  []byte
}

func sintField(tag uint32, value int64) protoField {
	return protoField{tag: tag, kind: kindSint, num: value}
}

func strField(tag uint32, value string) protoField {
	return protoField{tag: tag, kind: kindBytes, raw: []byte(value)}
}

func bytesField(tag uint32, value []byte) protoField {
	return protoField{tag: tag, kind: kindBytes, raw: value}
}

func floatField(tag uint32, value float32) protoField {
	return protoField{tag: tag, kind: kindFloat, f32: value}
}

func le32(value uint32) [4]byte {
	return [4]byte{byte(value), byte(value >> 8), byte(value >> 16), byte(value >> 24)}
}

func be32(value uint32) [4]byte {
	return [4]byte{byte(value >> 24), byte(value >> 16), byte(value >> 8), byte(value)}
}

func appendVarint(dst []byte, value uint64) []byte {
	for value > 0x7f {
		dst = append(dst, byte(value&0x7f)|0x80)
		value >>= 7
	}
	return append(dst, byte(value))
}

func zigzag(value int64) uint64 {
	if value < 0 {
		return uint64(-value)*2 - 1
	}
	return uint64(value) * 2
}

func encodeProto(fields []protoField) []byte {
	out := make([]byte, 0, 64)
	for _, field := range fields {
		switch field.kind {
		case kindSint:
			out = appendVarint(out, uint64(field.tag)<<3)
			out = appendVarint(out, zigzag(field.num))
		case kindBytes:
			if len(field.raw) == 0 {
				continue
			}
			out = appendVarint(out, uint64(field.tag)<<3|2)
			out = appendVarint(out, uint64(len(field.raw)))
			out = append(out, field.raw...)
		case kindFloat:
			out = appendVarint(out, uint64(field.tag)<<3|5)
			bits := math.Float32bits(field.f32)
			out = append(out, byte(bits), byte(bits>>8), byte(bits>>16), byte(bits>>24))
		}
	}
	return out
}
