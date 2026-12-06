// Package treegen encodes view trees for tests, without the SDK.
package treegen

import "core:encoding/endian"
import abi "../../shell/abi"

// Spec is one node of a tree to encode. parent is an index into the specs, or -1 for the root.
Spec :: struct {
	key:     u64,
	kind:    abi.Node_Kind,
	parent:  int,
	text:    string,
	handler: u32,
	payload: []byte,
	value:   f32,
	state:   u32,
	icon:    u32,
	// time is a card's update time. Only a card takes it.
	time:    string,
}

// encode makes view tree bytes in pre-order with Merkle hashes, as the SDK does.
encode :: proc(specs: []Spec) -> []byte {
	hashes := make([]u64, len(specs))
	defer delete(hashes)
	for i := len(specs) - 1; i >= 0; i -= 1 {
		s := specs[i]
		h := mix(14695981039346656037, u64(s.kind))
		h = mix(h, u64(len(s.text)))
		for b in transmute([]byte)s.text {
			h = mix(h, u64(b))
		}
		h = mix(h, u64(s.handler))
		h = mix(h, u64(len(s.payload)))
		for b in s.payload {
			h = mix(h, u64(b))
		}
		h = mix(h, u64(transmute(u32)s.value))
		h = mix(h, u64(s.state))
		h = mix(h, u64(s.icon))
		h = mix(h, u64(len(s.time)))
		for b in transmute([]byte)s.time {
			h = mix(h, u64(b))
		}
		for j in i + 1 ..< len(specs) {
			if specs[j].parent == i {
				h = mix(h, hashes[j])
			}
		}
		hashes[i] = h
	}
	out := make([dynamic]byte)
	put_u16(&out, abi.ABI_MAJOR)
	put_u16(&out, abi.ABI_MINOR)
	put_u32(&out, u32(len(specs)))
	for s, i in specs {
		props := make([dynamic]byte)
		defer delete(props)
		count := 0
		if s.text != "" {
			prop(&props, .Text, .String)
			put_u32(&props, u32(len(s.text)))
			append(&props, ..transmute([]byte)s.text)
			count += 1
		}
		if s.time != "" {
			prop(&props, .Time, .String)
			put_u32(&props, u32(len(s.time)))
			append(&props, ..transmute([]byte)s.time)
			count += 1
		}
		#partial switch s.kind {
		case .Button:
			prop(&props, .Handler, .U32)
			put_u32(&props, s.handler)
			prop(&props, .Payload, .Bytes)
			put_u32(&props, u32(len(s.payload)))
			append(&props, ..s.payload)
			count += 2
		case .Icon_Button:
			prop(&props, .Icon, .U32)
			put_u32(&props, s.icon)
			prop(&props, .Handler, .U32)
			put_u32(&props, s.handler)
			prop(&props, .Payload, .Bytes)
			put_u32(&props, u32(len(s.payload)))
			append(&props, ..s.payload)
			count += 3
		case .Progress:
			prop(&props, .Value, .F32)
			put_u32(&props, transmute(u32)s.value)
			count += 1
		case .Status:
			prop(&props, .State, .U32)
			put_u32(&props, s.state)
			count += 1
		}
		put_u64(&out, s.key)
		append(&out, u8(s.kind))
		put_u32(&out, abi.ROOT_PARENT if s.parent < 0 else u32(s.parent))
		put_u64(&out, hashes[i])
		put_u16(&out, u16(count))
		append(&out, ..props[:])
	}
	return out[:]
}

mix :: proc(h, v: u64) -> u64 {
	return (h ~ v) * 1099511628211
}

prop :: proc(out: ^[dynamic]byte, id: abi.Prop_Id, type: abi.Prop_Type) {
	put_u16(out, u16(id))
	append(out, u8(type))
}

put_u16 :: proc(out: ^[dynamic]byte, v: u16) {
	b: [2]byte
	endian.put_u16(b[:], .Little, v)
	append(out, ..b[:])
}

put_u32 :: proc(out: ^[dynamic]byte, v: u32) {
	b: [4]byte
	endian.put_u32(b[:], .Little, v)
	append(out, ..b[:])
}

put_u64 :: proc(out: ^[dynamic]byte, v: u64) {
	b: [8]byte
	endian.put_u64(b[:], .Little, v)
	append(out, ..b[:])
}
