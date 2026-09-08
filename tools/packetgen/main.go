// Command packetgen compiles schema/packets.yaml into a Go codec and a GDScript
// codec. Both sides are generated from one file so the wire format cannot drift
// between server and client.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"go/format"
	"os"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

type Field struct {
	Name  string `yaml:"name"`
	Type  string `yaml:"type"`
	Array string `yaml:"array"`
	// Enum names a declared enum whose values this u8 field carries. It changes
	// nothing on the wire; it ties the field to the generated constants and lets
	// the generator refuse an enum that nothing uses.
	Enum string `yaml:"enum"`
}

// EnumValue is one named u8 value.
type EnumValue struct {
	Name  string `yaml:"name"`
	Value uint8  `yaml:"value"`
}

// Enum is a set of named u8 values. Both codecs get constants for every value,
// so a magic number like `type = 1` never has to be explained in a comment on
// either side.
type Enum struct {
	Name   string      `yaml:"name"`
	Values []EnumValue `yaml:"values"`
}

type Packet struct {
	Name   string  `yaml:"name"`
	Opcode uint16  `yaml:"opcode"`
	Dir    string  `yaml:"dir"`
	Fields []Field `yaml:"fields"`
}

type Schema struct {
	// Enums is a slice, not a map, so declaration order is preserved in both
	// outputs.
	Enums   []Enum             `yaml:"enums"`
	Structs map[string][]Field `yaml:"structs"`
	Packets []Packet           `yaml:"packets"`
}

// goScalar maps a schema type to (Go type, codec method suffix).
var goScalar = map[string][2]string{
	"u8":     {"uint8", "U8"},
	"u16":    {"uint16", "U16"},
	"u32":    {"uint32", "U32"},
	"u64":    {"uint64", "U64"},
	"i16":    {"int16", "I16"},
	"i32":    {"int32", "I32"},
	"i64":    {"int64", "I64"},
	"f32":    {"float32", "F32"},
	"bool":   {"bool", "Bool"},
	"string": {"string", "String"},
	// bytes is a u16-length-prefixed blob. The codec method is Blob, not
	// Bytes: Writer.Bytes() already means "the encoded frame so far".
	"bytes": {"[]byte", "Blob"},
}

// gdScalar maps a schema type to (StreamPeerBuffer put, get, GDScript type, zero).
var gdScalar = map[string][4]string{
	"u8":     {"put_u8", "get_u8", "int", "0"},
	"u16":    {"put_u16", "get_u16", "int", "0"},
	"u32":    {"put_u32", "get_u32", "int", "0"},
	"u64":    {"put_u64", "get_u64", "int", "0"},
	"i16":    {"put_16", "get_16", "int", "0"},
	"i32":    {"put_32", "get_32", "int", "0"},
	"i64":    {"put_64", "get_64", "int", "0"},
	"f32":    {"put_float", "get_float", "float", "0.0"},
	"bool":   {"put_u8", "get_u8", "bool", "false"},
	"string": {"_put_string", "_get_string", "String", "\"\""},
	"bytes":  {"_put_bytes", "_get_bytes", "PackedByteArray", "PackedByteArray()"},
}

// The two scalar tables must cover exactly the same set of schema types.
// checkField consults only goScalar, and only the Go output is parse-checked
// (format.Source in main); a type in one table and not the other therefore
// yields a compiling server and a GDScript file full of empty substitutions
// read out of the nil map -- silently broken, and the drift check in
// `make test` only prints a note. Fail at startup instead.
func init() {
	for t := range goScalar {
		if _, ok := gdScalar[t]; !ok {
			fatal("scalar %q is in goScalar but missing from gdScalar", t)
		}
	}
	for t := range gdScalar {
		if _, ok := goScalar[t]; !ok {
			fatal("scalar %q is in gdScalar but missing from goScalar", t)
		}
	}
}

func main() {
	schemaPath := flag.String("schema", "schema/packets.yaml", "input schema")
	goOut := flag.String("go-out", "", "generated Go file")
	gdOut := flag.String("gd-out", "", "generated GDScript file")
	flag.Parse()

	raw, err := os.ReadFile(*schemaPath)
	if err != nil {
		fatal("read schema: %v", err)
	}
	var s Schema
	if err := yaml.Unmarshal(raw, &s); err != nil {
		fatal("parse schema: %v", err)
	}
	validate(&s)

	if *goOut != "" {
		src := genGo(&s)
		formatted, err := format.Source(src)
		if err != nil {
			// Write the unformatted source so the syntax error is inspectable.
			_ = os.WriteFile(*goOut+".broken", src, 0o644)
			fatal("generated Go does not parse (dumped to %s.broken): %v", *goOut, err)
		}
		write(*goOut, formatted)
	}
	if *gdOut != "" {
		write(*gdOut, genGD(&s))
	}
}

var (
	enumNameRe  = regexp.MustCompile(`^[A-Z][A-Za-z0-9]*$`)
	enumValueRe = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
)

func validate(s *Schema) {
	enums := map[string]bool{}
	for _, e := range s.Enums {
		if !enumNameRe.MatchString(e.Name) {
			fatal("enum %q: name must be CamelCase", e.Name)
		}
		if enums[e.Name] {
			fatal("enum %s declared twice", e.Name)
		}
		enums[e.Name] = true
		if len(e.Values) == 0 {
			fatal("enum %s has no values", e.Name)
		}
		names := map[string]bool{}
		values := map[uint8]string{}
		for _, v := range e.Values {
			if !enumValueRe.MatchString(v.Name) {
				fatal("enum %s: value %q must be snake_case", e.Name, v.Name)
			}
			if names[v.Name] {
				fatal("enum %s: value %s declared twice", e.Name, v.Name)
			}
			names[v.Name] = true
			if prev, dup := values[v.Value]; dup {
				fatal("enum %s: %d used by both %s and %s", e.Name, v.Value, prev, v.Name)
			}
			values[v.Value] = v.Name
		}
	}

	seen := map[uint16]string{}
	for _, p := range s.Packets {
		if prev, dup := seen[p.Opcode]; dup {
			fatal("opcode 0x%04X used by both %s and %s", p.Opcode, prev, p.Name)
		}
		seen[p.Opcode] = p.Name
		if p.Dir != "c2s" && p.Dir != "s2c" {
			fatal("packet %s: dir must be c2s or s2c, got %q", p.Name, p.Dir)
		}
		for _, f := range p.Fields {
			checkField(p.Name, f, s)
		}
	}
	for name, fields := range s.Structs {
		for _, f := range fields {
			if f.Array != "" {
				fatal("struct %s: nested arrays are not supported", name)
			}
			checkField(name, f, s)
		}
	}
}

func checkField(owner string, f Field, s *Schema) {
	if f.Array != "" {
		if f.Enum != "" {
			fatal("%s.%s: an array field cannot carry an enum", owner, f.Name)
		}
		if _, ok := s.Structs[f.Array]; !ok {
			fatal("%s.%s: array of unknown struct %q", owner, f.Name, f.Array)
		}
		return
	}
	if _, ok := goScalar[f.Type]; !ok {
		fatal("%s.%s: unknown type %q", owner, f.Name, f.Type)
	}
	if f.Enum != "" {
		if f.Type != "u8" {
			fatal("%s.%s: enum fields must be u8, got %q", owner, f.Name, f.Type)
		}
		if !hasEnum(s, f.Enum) {
			fatal("%s.%s: unknown enum %q", owner, f.Name, f.Enum)
		}
	}
}

func hasEnum(s *Schema, name string) bool {
	for _, e := range s.Enums {
		if e.Name == name {
			return true
		}
	}
	return false
}

// enumUsers lists the fields that carry an enum, for the generated doc comment.
func enumUsers(s *Schema, name string) []string {
	var out []string
	for _, pk := range s.Packets {
		for _, f := range pk.Fields {
			if f.Enum == name {
				out = append(out, pk.Name+"."+f.Name)
			}
		}
	}
	for _, st := range sortedStructNames(s) {
		for _, f := range s.Structs[st] {
			if f.Enum == name {
				out = append(out, st+"."+f.Name)
			}
		}
	}
	return out
}

// exported converts snake_case to the Go exported CamelCase spelling.
func exported(s string) string {
	parts := strings.Split(s, "_")
	for i, p := range parts {
		if p == "" {
			continue
		}
		switch p {
		case "id":
			parts[i] = "ID"
		case "hp":
			parts[i] = "HP"
		case "sp":
			parts[i] = "SP"
		case "ok":
			parts[i] = "OK"
		case "st", "ht", "dx", "iq":
			// The four Metin2 status points are initialisms, like HP.
			parts[i] = strings.ToUpper(p)
		default:
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return strings.Join(parts, "")
}

func sortedStructNames(s *Schema) []string {
	names := make([]string, 0, len(s.Structs))
	for n := range s.Structs {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// ------------------------------------------------------------------ Go

func genGo(s *Schema) []byte {
	var b bytes.Buffer
	p := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }

	p("// Code generated by tools/packetgen from schema/packets.yaml. DO NOT EDIT.")
	p("")
	p("package protocol")
	p("")

	p("// Opcodes.")
	p("const (")
	for _, pk := range s.Packets {
		p("\tOp%s uint16 = 0x%04X", pk.Name, pk.Opcode)
	}
	p(")")
	p("")

	p("// OpcodeName maps an opcode to its schema name, for logging.")
	// Direction is in the schema; without it on the Go side the server has no
	// way to tell a packet a client may send from one only it may send.
	p("// clientOpcodes is every opcode declared `dir: c2s`. The server refuses")
	p("// anything else *before* decoding it: an s2c opcode arriving from a client")
	p("// is not a packet, it is a probe, and decoding one would allocate for it.")
	p("var clientOpcodes = map[uint16]bool{")
	for _, pk := range s.Packets {
		if pk.Dir == "c2s" {
			p("\tOp%s: true,", pk.Name)
		}
	}
	p("}")
	p("")
	p("// IsClientPacket reports whether op is one a client is allowed to send.")
	p("func IsClientPacket(op uint16) bool { return clientOpcodes[op] }")
	p("")

	p("var OpcodeName = map[uint16]string{")
	for _, pk := range s.Packets {
		p("\tOp%s: %q,", pk.Name, pk.Name)
	}
	p("}")
	p("")

	for _, e := range s.Enums {
		users := enumUsers(s, e.Name)
		if len(users) == 0 {
			p("// %s values. Used by: (nothing yet).", e.Name)
		} else {
			p("// %s values. Used by: %s.", e.Name, strings.Join(users, ", "))
		}
		p("const (")
		for _, v := range e.Values {
			p("\t%s%s uint8 = %d", e.Name, exported(v.Name), v.Value)
		}
		p(")")
		p("")
		if e.Name == "ChatType" {
			p("// Backwards-compatibility aliases for reconciled chat types.")
			p("const (")
			p("\tChatTypeShout = ChatTypeCall")
			p("\tChatTypeParty = ChatTypeGroup")
			p(")")
			p("")
		}
		p("// %sChannels lists the display channel names in schema order.", e.Name)
		p("var %sChannels = []string{", e.Name)
		for _, v := range e.Values {
			p("\t%q,", exported(v.Name))
		}
		p("}")
		p("")
		p("// %sName maps a %s value to its schema name. Membership is the validity", e.Name, e.Name)
		p("// check for a value that arrived off the wire.")
		p("var %sName = map[uint8]string{", e.Name)
		for _, v := range e.Values {
			p("\t%s%s: %q,", e.Name, exported(v.Name), v.Name)
		}
		p("}")
		p("")
	}

	for _, name := range sortedStructNames(s) {
		fields := s.Structs[name]
		p("type %s struct {", name)
		for _, f := range fields {
			p("\t%s %s", exported(f.Name), goScalar[f.Type][0])
		}
		p("}")
		p("")
		p("func (v *%s) encode(w *Writer) {", name)
		for _, f := range fields {
			p("\tw.%s(v.%s)", goScalar[f.Type][1], exported(f.Name))
		}
		p("}")
		p("")
		p("func (v *%s) decode(r *Reader) {", name)
		for _, f := range fields {
			p("\tv.%s = r.%s()", exported(f.Name), goScalar[f.Type][1])
		}
		p("}")
		p("")
	}

	for _, pk := range s.Packets {
		p("// %s is sent %s.", pk.Name, dirWords(pk.Dir))
		p("type %s struct {", pk.Name)
		for _, f := range pk.Fields {
			if f.Array != "" {
				p("\t%s []%s", exported(f.Name), f.Array)
			} else {
				p("\t%s %s", exported(f.Name), goScalar[f.Type][0])
			}
		}
		p("}")
		p("")
		p("func (p *%s) Op() uint16 { return Op%s }", pk.Name, pk.Name)
		p("")
		p("func (p *%s) Encode(w *Writer) {", pk.Name)
		for _, f := range pk.Fields {
			fn := exported(f.Name)
			if f.Array != "" {
				p("\tw.U16(uint16(len(p.%s)))", fn)
				p("\tfor i := range p.%s {", fn)
				p("\t\tp.%s[i].encode(w)", fn)
				p("\t}")
			} else {
				p("\tw.%s(p.%s)", goScalar[f.Type][1], fn)
			}
		}
		p("}")
		p("")
		p("func (p *%s) Decode(r *Reader) error {", pk.Name)
		for _, f := range pk.Fields {
			fn := exported(f.Name)
			if f.Array != "" {
				p("\tif n := r.Count(); n > 0 {")
				p("\t\tp.%s = make([]%s, n)", fn, f.Array)
				p("\t\tfor i := 0; i < n; i++ {")
				p("\t\t\tp.%s[i].decode(r)", fn)
				p("\t\t}")
				p("\t}")
			} else {
				p("\tp.%s = r.%s()", fn, goScalar[f.Type][1])
			}
		}
		p("\treturn r.Err()")
		p("}")
		p("")
	}

	p("// NewByOpcode returns a zero packet for an opcode, or nil if unknown.")
	p("func NewByOpcode(op uint16) Packet {")
	p("\tswitch op {")
	for _, pk := range s.Packets {
		p("\tcase Op%s:", pk.Name)
		p("\t\treturn &%s{}", pk.Name)
	}
	p("\t}")
	p("\treturn nil")
	p("}")

	return b.Bytes()
}

func dirWords(dir string) string {
	if dir == "c2s" {
		return "client to server"
	}
	return "server to client"
}

// ------------------------------------------------------------- GDScript

func genGD(s *Schema) []byte {
	var b bytes.Buffer
	p := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }

	p("# Code generated by tools/packetgen from schema/packets.yaml. DO NOT EDIT.")
	p("class_name Packets")
	p("extends RefCounted")
	p("")
	p("# Opcodes")
	for _, pk := range s.Packets {
		p("const OP_%s := 0x%04X", screamingSnake(pk.Name), pk.Opcode)
	}
	p("")
	p("const OPCODE_NAME := {")
	for _, pk := range s.Packets {
		p("\t0x%04X: \"%s\",", pk.Opcode, pk.Name)
	}
	p("}")
	p("")

	for _, e := range s.Enums {
		p("# %s", e.Name)
		for _, v := range e.Values {
			p("const %s_%s := %d", screamingSnake(e.Name), strings.ToUpper(v.Name), v.Value)
		}
		if e.Name == "ChatType" {
			p("const CHAT_TYPE_SHOUT := CHAT_TYPE_CALL")
			p("const CHAT_TYPE_PARTY := CHAT_TYPE_GROUP")
		}
		p("")
		p("const %s_NAMES := {", screamingSnake(e.Name))
		for _, v := range e.Values {
			p("\t%d: \"%s\",", v.Value, exported(v.Name))
		}
		p("}")
		p("")
		p("const %s_CHANNELS := [", screamingSnake(e.Name))
		for _, v := range e.Values {
			p("\t\"%s\",", exported(v.Name))
		}
		p("]")
		p("")
		p("const %s_VALUES := [", screamingSnake(e.Name))
		for _, v := range e.Values {
			p("\t\"%s\",", exported(v.Name))
		}
		p("]")
		p("")
	}
	p("static func _put_string(w: StreamPeerBuffer, s: String) -> void:")
	p("\tvar bytes := s.to_utf8_buffer()")
	p("\tw.put_u16(bytes.size())")
	p("\tw.put_data(bytes)")
	p("")
	p("static func _get_string(r: StreamPeerBuffer) -> String:")
	p("\tvar n := r.get_u16()")
	p("\tif n == 0:")
	p("\t\treturn \"\"")
	p("\tvar res := r.get_data(n)")
	p("\tif res[0] != OK:")
	p("\t\treturn \"\"")
	p("\treturn (res[1] as PackedByteArray).get_string_from_utf8()")
	p("")
	p("static func _put_bytes(w: StreamPeerBuffer, b: PackedByteArray) -> void:")
	p("\tw.put_u16(b.size())")
	p("\tif b.size() > 0:")
	p("\t\tw.put_data(b)")
	p("")
	p("static func _get_bytes(r: StreamPeerBuffer) -> PackedByteArray:")
	p("\tvar n := r.get_u16()")
	p("\tif n == 0:")
	p("\t\treturn PackedByteArray()")
	p("\tvar res := r.get_data(n)")
	p("\tif res[0] != OK:")
	p("\t\treturn PackedByteArray()")
	p("\treturn res[1] as PackedByteArray")
	p("")

	for _, name := range sortedStructNames(s) {
		fields := s.Structs[name]
		p("class %s extends RefCounted:", name)
		for _, f := range fields {
			p("\tvar %s: %s = %s", f.Name, gdScalar[f.Type][2], gdScalar[f.Type][3])
		}
		p("")
		p("\tfunc encode(w: StreamPeerBuffer) -> void:")
		for _, f := range fields {
			p("\t\t%s", gdPut(f, "w", f.Name))
		}
		p("")
		p("\tfunc decode(r: StreamPeerBuffer) -> void:")
		for _, f := range fields {
			p("\t\t%s = %s", f.Name, gdGet(f, "r"))
		}
		p("")
	}

	for _, pk := range s.Packets {
		p("class %s extends RefCounted:", pk.Name)
		p("\tconst OPCODE := 0x%04X", pk.Opcode)
		if len(pk.Fields) == 0 {
			p("\tvar _empty := true")
		}
		for _, f := range pk.Fields {
			if f.Array != "" {
				p("\tvar %s: Array = []", f.Name)
			} else {
				p("\tvar %s: %s = %s", f.Name, gdScalar[f.Type][2], gdScalar[f.Type][3])
			}
		}
		p("")
		p("\tfunc opcode() -> int:")
		p("\t\treturn OPCODE")
		p("")
		p("\tfunc encode(w: StreamPeerBuffer) -> void:")
		if len(pk.Fields) == 0 {
			p("\t\tpass")
		}
		for _, f := range pk.Fields {
			if f.Array != "" {
				p("\t\tw.put_u16(%s.size())", f.Name)
				p("\t\tfor item in %s:", f.Name)
				p("\t\t\titem.encode(w)")
			} else {
				p("\t\t%s", gdPut(f, "w", f.Name))
			}
		}
		p("")
		p("\tfunc decode(r: StreamPeerBuffer) -> void:")
		if len(pk.Fields) == 0 {
			p("\t\tpass")
		}
		for _, f := range pk.Fields {
			if f.Array != "" {
				p("\t\tvar n_%s := r.get_u16()", f.Name)
				p("\t\t%s = []", f.Name)
				p("\t\tfor _i in range(n_%s):", f.Name)
				p("\t\t\tvar item := Packets.%s.new()", f.Array)
				p("\t\t\titem.decode(r)")
				p("\t\t\t%s.append(item)", f.Name)
			} else {
				p("\t\t%s = %s", f.Name, gdGet(f, "r"))
			}
		}
		p("")
	}

	p("static func new_by_opcode(op: int):")
	for i, pk := range s.Packets {
		kw := "elif"
		if i == 0 {
			kw = "if"
		}
		p("\t%s op == 0x%04X:", kw, pk.Opcode)
		p("\t\treturn Packets.%s.new()", pk.Name)
	}
	p("\treturn null")

	return b.Bytes()
}

func gdPut(f Field, w, expr string) string {
	switch f.Type {
	case "string":
		return fmt.Sprintf("Packets._put_string(%s, %s)", w, expr)
	case "bytes":
		return fmt.Sprintf("Packets._put_bytes(%s, %s)", w, expr)
	case "bool":
		return fmt.Sprintf("%s.put_u8(1 if %s else 0)", w, expr)
	default:
		return fmt.Sprintf("%s.%s(%s)", w, gdScalar[f.Type][0], expr)
	}
}

func gdGet(f Field, r string) string {
	switch f.Type {
	case "string":
		return fmt.Sprintf("Packets._get_string(%s)", r)
	case "bytes":
		return fmt.Sprintf("Packets._get_bytes(%s)", r)
	case "bool":
		return fmt.Sprintf("%s.get_u8() != 0", r)
	default:
		return fmt.Sprintf("%s.%s()", r, gdScalar[f.Type][1])
	}
}

func screamingSnake(camel string) string {
	var out []rune
	for i, c := range camel {
		if c >= 'A' && c <= 'Z' && i > 0 {
			out = append(out, '_')
		}
		out = append(out, c)
	}
	return strings.ToUpper(string(out))
}

func write(path string, data []byte) {
	if err := os.WriteFile(path, data, 0o644); err != nil {
		fatal("write %s: %v", path, err)
	}
	fmt.Printf("packetgen: wrote %s (%d bytes)\n", path, len(data))
}

func fatal(f string, a ...any) {
	fmt.Fprintf(os.Stderr, "packetgen: "+f+"\n", a...)
	os.Exit(1)
}
