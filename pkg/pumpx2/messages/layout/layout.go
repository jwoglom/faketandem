// Package layout describes each message's cargo as data: which bytes hold
// which field, and how. The Go message types read and build their cargo in
// code, which only Go can run; a layout says the same thing in a form another
// language can generate a codec from, as ESP-Sim does for its C pump.
//
// layouts.json is derived from the message types' Parse methods (Infer) and
// then held to them: Infer runs each layout against the type's own Parse and
// constructors on generated values and records which of the two it reproduces.
// tools/msglayout writes the file, and TestLayoutsAreCurrent fails when a
// message type has changed since.
package layout

import (
	"bytes"
	_ "embed" // for layouts.json
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
)

// Kind is how a field's bytes are read.
type Kind string

// The kinds. Every multi-byte number is little-endian.
const (
	// U8 is one unsigned byte, I8 one signed byte.
	U8 Kind = "u8"
	I8 Kind = "i8"
	// Bool is one byte, true when not zero. BoolOne is true only when the
	// byte is 1. Both are written as 1.
	Bool    Kind = "bool"
	BoolOne Kind = "bool1"
	// U16, U32 and U64 are unsigned integers of 2, 4 and 8 bytes, and I32 a
	// signed one of 4.
	U16 Kind = "u16"
	U32 Kind = "u32"
	I32 Kind = "i32"
	U64 Kind = "u64"
	// F32 is an IEEE 754 single.
	F32 Kind = "f32"
	// String is Length bytes of text, ended by its first zero byte and
	// padded with zeros.
	String Kind = "string"
	// Bytes is Length bytes as they are.
	Bytes Kind = "bytes"
)

// Field is one field of a message's cargo.
type Field struct {
	// Name is the Go field's name, and Java the pumpX2 field's.
	Name string `json:"name"`
	Java string `json:"java,omitempty"`
	Kind Kind   `json:"kind"`
	// Offset is where the field starts in the cargo, and Length how many
	// bytes it takes.
	Offset int `json:"offset"`
	Length int `json:"length"`
}

// Message is one message class and the layout of its cargo.
type Message struct {
	Name                    string `json:"name"`
	GoType                  string `json:"go_type"`
	Type                    string `json:"type"`
	OpCode                  int    `json:"opcode"`
	Characteristic          string `json:"characteristic"`
	Size                    int    `json:"size"`
	VariableSize            bool   `json:"variable_size,omitempty"`
	Stream                  bool   `json:"stream,omitempty"`
	Signed                  bool   `json:"signed,omitempty"`
	ModifiesInsulinDelivery bool   `json:"modifies_insulin_delivery,omitempty"`
	MinAPI                  string `json:"min_api"`
	SupportedDevices        string `json:"supported_devices"`
	Request                 string `json:"request,omitempty"`
	Response                string `json:"response,omitempty"`

	// Fields are the fields Parse reads straight from the cargo, in cargo
	// order.
	Fields []Field `json:"fields"`
	// Complete says Fields is everything Parse reads: it reads no byte the
	// layout cannot describe. Notes say what it could not, when not.
	Complete bool     `json:"complete"`
	Notes    []string `json:"notes,omitempty"`
	// ParseVerified says Decode gave what the type's own Parse gave on every
	// generated cargo. EncodeVerified says Encode gave the cargo the type's
	// own constructor built from every set of generated values, so the bytes
	// no field covers are zero.
	ParseVerified  bool `json:"parse_verified"`
	EncodeVerified bool `json:"encode_verified"`
}

//go:embed layouts.json
var layoutsJSON []byte

// All returns the layout of every message class, by name, as recorded in
// layouts.json.
func All() ([]Message, error) {
	var out []Message
	if err := json.Unmarshal(layoutsJSON, &out); err != nil {
		return nil, fmt.Errorf("layouts.json: %w", err)
	}
	return out, nil
}

// Decode reads m's fields out of cargo, keyed by Go field name: int64 for the
// integers but U64, which is a *big.Int, bool, float32, string and []byte.
func Decode(m Message, cargo []byte) (map[string]interface{}, error) {
	out := map[string]interface{}{}
	for _, f := range m.Fields {
		if f.Offset < 0 || f.Offset+f.Length > len(cargo) {
			return nil, fmt.Errorf("%s.%s: bytes %d-%d of a %d-byte cargo", m.Name, f.Name, f.Offset, f.Offset+f.Length, len(cargo))
		}
		v, err := decodeField(f.Kind, cargo[f.Offset:f.Offset+f.Length])
		if err != nil {
			return nil, fmt.Errorf("%s.%s: %w", m.Name, f.Name, err)
		}
		out[f.Name] = v
	}
	return out, nil
}

func decodeField(kind Kind, b []byte) (interface{}, error) {
	switch kind {
	case U8:
		return int64(b[0]), nil
	case I8:
		return int64(int8(b[0])), nil
	case Bool:
		return b[0] != 0, nil
	case BoolOne:
		return b[0] == 1, nil
	case I32:
		return int64(int32(binary.LittleEndian.Uint32(b))), nil
	case U16:
		return int64(binary.LittleEndian.Uint16(b)), nil
	case U32:
		return int64(binary.LittleEndian.Uint32(b)), nil
	case U64:
		return new(big.Int).SetUint64(binary.LittleEndian.Uint64(b)), nil
	case F32:
		return math.Float32frombits(binary.LittleEndian.Uint32(b)), nil
	case String:
		end := 0
		for end < len(b) && b[end] != 0 {
			end++
		}
		return string(b[:end]), nil
	case Bytes:
		return append([]byte{}, b...), nil
	}
	return nil, fmt.Errorf("unknown kind %q", kind)
}

// Encode builds m's cargo from values, as Decode returns them. A field left
// out, and every byte no field covers, is zero.
func Encode(m Message, values map[string]interface{}) ([]byte, error) {
	cargo := make([]byte, m.Size)
	for _, f := range m.Fields {
		if f.Offset < 0 || f.Offset+f.Length > len(cargo) {
			return nil, fmt.Errorf("%s.%s: bytes %d-%d of a %d-byte cargo", m.Name, f.Name, f.Offset, f.Offset+f.Length, len(cargo))
		}
		v, ok := values[f.Name]
		if !ok {
			continue
		}
		b := cargo[f.Offset : f.Offset+f.Length]
		switch f.Kind {
		case U8, I8:
			b[0] = byte(v.(int64))
		case Bool, BoolOne:
			if v.(bool) {
				b[0] = 1
			}
		case U16:
			binary.LittleEndian.PutUint16(b, uint16(v.(int64)))
		case U32, I32:
			binary.LittleEndian.PutUint32(b, uint32(v.(int64)))
		case U64:
			binary.LittleEndian.PutUint64(b, v.(*big.Int).Uint64())
		case F32:
			binary.LittleEndian.PutUint32(b, math.Float32bits(v.(float32)))
		case String:
			copy(b, v.(string))
		case Bytes:
			copy(b, v.([]byte))
		default:
			return nil, fmt.Errorf("%s.%s: unknown kind %q", m.Name, f.Name, f.Kind)
		}
	}
	return cargo, nil
}

// Marshal is layouts.json's encoding of layouts: one message to a line, so a
// change to one message type is a change to one line.
func Marshal(layouts []Message) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString("[\n")
	for i, m := range layouts {
		line, err := json.Marshal(m)
		if err != nil {
			return nil, err
		}
		buf.Write(line)
		if i < len(layouts)-1 {
			buf.WriteByte(',')
		}
		buf.WriteByte('\n')
	}
	buf.WriteString("]\n")
	return buf.Bytes(), nil
}
