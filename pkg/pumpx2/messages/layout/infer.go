package layout

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"hash/fnv"
	"math"
	"math/big"
	"math/rand"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/jwoglom/faketandem/pkg/pumpx2/messages"
)

// messagePackages are the directories under pkg/pumpx2/messages that hold
// message types.
var messagePackages = []string{"authentication", "control", "controlstream", "currentstatus", "historylog"}

// Infer derives the layout of every registered message class from the Parse
// methods in the message packages under messagesDir (pkg/pumpx2/messages),
// and checks each against the class's own Parse and constructors. The caller
// imports pkg/pumpx2/messages/all, so that the classes are registered.
func Infer(messagesDir string) ([]Message, error) {
	parses, err := parseMethods(messagesDir)
	if err != nil {
		return nil, err
	}
	var out []Message
	for _, c := range messages.Classes() {
		t := c.GoType()
		goType := path.Base(t.PkgPath()) + "." + t.Name()
		m := Message{
			Name:                    c.Name,
			GoType:                  goType,
			Type:                    string(c.Props.Type),
			OpCode:                  c.Props.OpCode,
			Characteristic:          string(c.Props.Characteristic),
			Size:                    c.Props.Size,
			VariableSize:            c.Props.VariableSize,
			Stream:                  c.Props.Stream,
			Signed:                  c.Props.Signed,
			ModifiesInsulinDelivery: c.Props.ModifiesInsulinDelivery,
			MinAPI:                  c.Props.MinAPI,
			SupportedDevices:        c.Props.SupportedDevices,
			Request:                 c.Props.Request,
			Response:                c.Props.Response,
			Fields:                  []Field{},
		}
		decl, ok := parses[goType]
		if !ok {
			m.Notes = append(m.Notes, "no Parse method of its own")
		} else {
			inferFields(&m, decl, t)
		}
		if m.Complete && m.VariableSize {
			m.Complete = false
			m.Notes = append(m.Notes, "variable size")
		}
		if m.Complete {
			m.ParseVerified = verifyParse(c, m)
			why := verifyEncode(c, m)
			m.EncodeVerified = why == ""
			if why != "" {
				m.Notes = append(m.Notes, "encode: "+why)
			}
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// parseDecl is a type's Parse method, with the type's other methods and its
// package's integer constants, which Parse may call and name.
type parseDecl struct {
	fn      *ast.FuncDecl
	fset    *token.FileSet
	methods map[string]*ast.FuncDecl
	consts  map[string]int
}

// parseMethods finds every Parse method, keyed "package.Type".
func parseMethods(messagesDir string) (map[string]parseDecl, error) {
	out := map[string]parseDecl{}
	for _, pkg := range messagePackages {
		fset := token.NewFileSet()
		methods, consts, err := parsePackage(fset, filepath.Join(messagesDir, pkg))
		if err != nil {
			return nil, err
		}
		for typeName, byName := range methods {
			if parse, ok := byName["Parse"]; ok {
				out[pkg+"."+typeName] = parseDecl{fn: parse, fset: fset, methods: byName, consts: consts}
			}
		}
	}
	return out, nil
}

// parsePackage reads a directory's Go files, tests aside, for each type's
// methods and the package's integer constants.
func parsePackage(fset *token.FileSet, dir string) (map[string]map[string]*ast.FuncDecl, map[string]int, error) {
	methods := map[string]map[string]*ast.FuncDecl{}
	consts := map[string]int{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, err
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, 0)
		if err != nil {
			return nil, nil, err
		}
		for _, d := range file.Decls {
			collectConsts(d, consts)
			if fn, ok := d.(*ast.FuncDecl); ok {
				recordMethod(fn, methods)
			}
		}
	}
	return methods, consts, nil
}

func recordMethod(fn *ast.FuncDecl, methods map[string]map[string]*ast.FuncDecl) {
	if fn.Recv == nil || len(fn.Recv.List) != 1 || fn.Body == nil {
		return
	}
	star, ok := fn.Recv.List[0].Type.(*ast.StarExpr)
	if !ok {
		return
	}
	id, ok := star.X.(*ast.Ident)
	if !ok {
		return
	}
	if methods[id.Name] == nil {
		methods[id.Name] = map[string]*ast.FuncDecl{}
	}
	methods[id.Name][fn.Name.Name] = fn
}

// collectConsts records a declaration's constants that are integer literals.
func collectConsts(d ast.Decl, consts map[string]int) {
	gen, ok := d.(*ast.GenDecl)
	if !ok || gen.Tok != token.CONST {
		return
	}
	for _, spec := range gen.Specs {
		vs, ok := spec.(*ast.ValueSpec)
		if !ok || len(vs.Names) != len(vs.Values) {
			continue
		}
		for i, name := range vs.Names {
			if v, ok := constInt(vs.Values[i], nil); ok {
				consts[name.Name] = v
			}
		}
	}
}

type inferrer struct {
	m       *Message
	fset    *token.FileSet
	methods map[string]*ast.FuncDecl
	consts  map[string]int
	recv    string
	raw     string
	typ     reflect.Type
	// locals are the variables assigned one field's worth of the cargo.
	locals map[string]Field
	depth  int
	ok     bool
}

// inferFields reads a Parse method's top-level statements: each field it
// assigns straight from the cargo becomes a Field, and anything else it does
// with the cargo makes the layout incomplete.
func inferFields(m *Message, decl parseDecl, t reflect.Type) {
	fn := decl.fn
	in := &inferrer{m: m, fset: decl.fset, methods: decl.methods, consts: decl.consts, typ: t, locals: map[string]Field{}, ok: true}
	in.body(fn, 0)
	sort.SliceStable(m.Fields, func(i, j int) bool { return m.Fields[i].Offset < m.Fields[j].Offset })
	for i := 1; i < len(m.Fields); i++ {
		if prev := m.Fields[i-1]; prev.Offset+prev.Length > m.Fields[i].Offset {
			in.note("%s and %s overlap", prev.Name, m.Fields[i].Name)
		}
	}
	for _, f := range m.Fields {
		if f.Offset+f.Length > m.Size {
			in.note("%s ends past the %d-byte cargo", f.Name, m.Size)
		}
	}
	m.Complete = in.ok
}

// body reads a method's statements, taking its parameter at index rawParam as
// the cargo. A method that names neither its receiver nor that parameter
// cannot read the cargo.
func (in *inferrer) body(fn *ast.FuncDecl, rawParam int) {
	recv, raw := "", ""
	if names := fn.Recv.List[0].Names; len(names) == 1 {
		recv = names[0].Name
	}
	var params []string
	for _, p := range fn.Type.Params.List {
		if len(p.Names) == 0 {
			params = append(params, "_")
		}
		for _, n := range p.Names {
			params = append(params, n.Name)
		}
	}
	if rawParam < len(params) {
		raw = params[rawParam]
	}
	if raw == "" || raw == "_" {
		return
	}
	savedRecv, savedRaw := in.recv, in.raw
	in.recv, in.raw = recv, raw
	for _, stmt := range fn.Body.List {
		in.statement(stmt)
	}
	in.recv, in.raw = savedRecv, savedRaw
}

// delegated follows `m.method(..., raw, ...)` into a method of the same type.
func (in *inferrer) delegated(x ast.Expr) bool {
	call, ok := x.(*ast.CallExpr)
	if !ok || in.depth >= 3 {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if recv, isIdent := sel0(sel); !ok || !isIdent || recv != in.recv {
		return false
	}
	fn, ok := in.methods[sel.Sel.Name]
	if !ok {
		return false
	}
	rawArg := -1
	for i, arg := range call.Args {
		if id, ok := arg.(*ast.Ident); ok && id.Name == in.raw {
			if rawArg >= 0 {
				return false
			}
			rawArg = i
		} else if in.usesRaw(arg) {
			return false
		}
	}
	if rawArg < 0 {
		return false
	}
	in.depth++
	in.body(fn, rawArg)
	in.depth--
	return true
}

func (in *inferrer) note(format string, args ...interface{}) {
	in.ok = false
	in.m.Notes = append(in.m.Notes, fmt.Sprintf(format, args...))
}

func (in *inferrer) source(n ast.Node) string {
	var buf bytes.Buffer
	if err := printer.Fprint(&buf, in.fset, n); err != nil {
		return "?"
	}
	s := strings.Join(strings.Fields(buf.String()), " ")
	if len(s) > 100 {
		s = s[:100] + "..."
	}
	return s
}

func (in *inferrer) usesRaw(n ast.Node) bool {
	found := false
	ast.Inspect(n, func(x ast.Node) bool {
		if id, ok := x.(*ast.Ident); ok && id.Name == in.raw {
			found = true
		}
		return !found
	})
	return found
}

func (in *inferrer) statement(stmt ast.Stmt) {
	switch s := stmt.(type) {
	case *ast.AssignStmt:
		in.assignment(s)
	case *ast.IfStmt:
		if !in.isLengthCheck(s) && in.usesRaw(s) {
			in.note("reads the cargo conditionally: %s", in.source(s.Cond))
		}
	case *ast.ExprStmt:
		if !in.isSetCargo(s.X) && !in.delegated(s.X) && in.usesRaw(s) {
			in.note("uses the cargo in %s", in.source(s))
		}
	case *ast.ReturnStmt:
		if len(s.Results) == 1 && in.delegated(s.Results[0]) {
			return
		}
		if in.usesRaw(s) {
			in.note("returns %s", in.source(s))
		}
	default:
		if in.usesRaw(stmt) {
			in.note("uses the cargo in %s", in.source(stmt))
		}
	}
}

// isLengthCheck recognizes `if len(raw) <op> ... { return ... }`.
func (in *inferrer) isLengthCheck(s *ast.IfStmt) bool {
	if s.Init != nil || s.Else != nil || len(s.Body.List) != 1 {
		return false
	}
	if _, ok := s.Body.List[0].(*ast.ReturnStmt); !ok {
		return false
	}
	onlyLen := true
	ast.Inspect(s.Cond, func(x ast.Node) bool {
		if call, ok := x.(*ast.CallExpr); ok {
			if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "len" {
				return false
			}
		}
		if id, ok := x.(*ast.Ident); ok && id.Name == in.raw {
			onlyLen = false
		}
		return true
	})
	return onlyLen
}

func (in *inferrer) isSetCargo(x ast.Expr) bool {
	call, ok := x.(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "SetCargo" {
		return false
	}
	if isHelperCall(call.Args[0], "messages", "RemoveSignedRequestHmacBytes") {
		return true
	}
	id, ok := call.Args[0].(*ast.Ident)
	return ok && id.Name == in.raw
}

func (in *inferrer) assignment(s *ast.AssignStmt) {
	if len(s.Lhs) != 1 || len(s.Rhs) != 1 {
		in.noteIfCargo(s)
		return
	}
	lhs, rhs := s.Lhs[0], s.Rhs[0]
	if id, ok := lhs.(*ast.Ident); ok {
		in.assignVariable(s, id, rhs)
		return
	}
	sel, ok := lhs.(*ast.SelectorExpr)
	if recv, isRecv := sel0(sel); !ok || !isRecv || recv != in.recv || s.Tok != token.ASSIGN {
		in.noteIfCargo(s)
		return
	}
	f, ok := in.field(rhs)
	if !ok {
		if in.usesRaw(rhs) || in.usesLocal(rhs) {
			in.note("%s = %s", sel.Sel.Name, in.source(rhs))
		}
		return // otherwise derived from fields already read
	}
	f.Name = sel.Sel.Name
	if sf, ok := in.typ.FieldByName(f.Name); ok {
		f.Java = sf.Tag.Get("pumpx2")
	}
	in.m.Fields = append(in.m.Fields, f)
}

// assignVariable takes an assignment to a variable: the cargo with its
// signature dropped, or a local holding one field's worth of the cargo.
func (in *inferrer) assignVariable(s *ast.AssignStmt, id *ast.Ident, rhs ast.Expr) {
	if id.Name == in.raw {
		if !isHelperCall(rhs, "messages", "RemoveSignedRequestHmacBytes") {
			in.note("replaces the cargo: %s", in.source(s))
		}
		return
	}
	if s.Tok == token.DEFINE {
		if f, ok := in.field(rhs); ok {
			in.locals[id.Name] = f
			return
		}
	}
	in.noteIfCargo(s)
}

func (in *inferrer) noteIfCargo(n ast.Node) {
	if in.usesRaw(n) {
		in.note("uses the cargo in %s", in.source(n))
	}
}

func (in *inferrer) usesLocal(n ast.Node) bool {
	found := false
	ast.Inspect(n, func(x ast.Node) bool {
		if id, ok := x.(*ast.Ident); ok {
			if _, isLocal := in.locals[id.Name]; isLocal {
				found = true
			}
		}
		return !found
	})
	return found
}

func sel0(sel *ast.SelectorExpr) (string, bool) {
	if sel == nil {
		return "", false
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok {
		return "", false
	}
	return id.Name, true
}

func isHelperCall(x ast.Expr, pkg, name string) bool {
	call, ok := x.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != name {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == pkg
}

// field recognizes the expressions that read one field straight from the
// cargo at constant offsets.
func (in *inferrer) field(x ast.Expr) (Field, bool) {
	switch e := x.(type) {
	case *ast.Ident:
		f, ok := in.locals[e.Name]
		return f, ok
	case *ast.ParenExpr:
		return in.field(e.X)
	case *ast.CompositeLit:
		return in.byteList(e)
	case *ast.BinaryExpr:
		return in.flag(e)
	case *ast.CallExpr:
		if conv, ok := e.Fun.(*ast.Ident); ok && len(e.Args) == 1 && (conv.Name == "int32" || conv.Name == "int64" || conv.Name == "int") {
			return in.converted(conv.Name, e.Args[0])
		}
		if f, ok := in.dropped(e); ok {
			return f, true
		}
		return in.helperRead(e)
	}
	return Field{}, false
}

// flag recognizes raw[N] != 0 and raw[N] == 1.
func (in *inferrer) flag(e *ast.BinaryExpr) (Field, bool) {
	off, ok := in.index(e.X)
	switch {
	case !ok:
	case e.Op == token.NEQ && in.isIntLit(e.Y, 0):
		return Field{Kind: Bool, Offset: off, Length: 1}, true
	case e.Op == token.EQL && in.isIntLit(e.Y, 1):
		return Field{Kind: BoolOne, Offset: off, Length: 1}, true
	}
	return Field{}, false
}

// converted recognizes what int32(...), int64(...) and int(...) wrap: a byte,
// signed through int8 or not, or a helper's 16- or 32-bit read.
func (in *inferrer) converted(conversion string, arg ast.Expr) (Field, bool) {
	if inner, ok := arg.(*ast.CallExpr); ok {
		if id, ok := inner.Fun.(*ast.Ident); ok && id.Name == "int8" && len(inner.Args) == 1 {
			if off, ok := in.index(inner.Args[0]); ok {
				return Field{Kind: I8, Offset: off, Length: 1}, true
			}
		}
		f, ok := in.helperRead(inner)
		switch {
		case ok && f.Kind == U32 && conversion == "int32":
			f.Kind = I32
			return f, true
		case ok && f.Kind == U16:
			return f, true
		}
		return Field{}, false
	}
	if masked, ok := arg.(*ast.BinaryExpr); ok && masked.Op == token.AND && in.isIntLit(masked.Y, 0xFF) {
		arg = masked.X
	}
	if off, ok := in.index(arg); ok {
		return Field{Kind: U8, Offset: off, Length: 1}, true
	}
	return Field{}, false
}

var helperKinds = map[string]struct {
	kind   Kind
	length int
}{
	"ReadShort":  {U16, 2},
	"ReadUint32": {U32, 4},
	"ReadUint64": {U64, 8},
	"ReadFloat":  {F32, 4},
}

func (in *inferrer) helperRead(call *ast.CallExpr) (Field, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return Field{}, false
	}
	if pkg, ok := sel0(sel); !ok || pkg != "helpers" || len(call.Args) < 2 {
		return Field{}, false
	}
	if id, ok := call.Args[0].(*ast.Ident); !ok || id.Name != in.raw {
		return Field{}, false
	}
	first, ok := constInt(call.Args[1], in.consts)
	if !ok {
		return Field{}, false
	}
	if hk, ok := helperKinds[sel.Sel.Name]; ok && len(call.Args) == 2 {
		return Field{Kind: hk.kind, Offset: first, Length: hk.length}, true
	}
	if len(call.Args) != 3 {
		return Field{}, false
	}
	second, ok := constInt(call.Args[2], in.consts)
	if !ok {
		return Field{}, false
	}
	switch sel.Sel.Name {
	case "ReadString":
		return Field{Kind: String, Offset: first, Length: second}, true
	case "CopyOfRange":
		if second > first {
			return Field{Kind: Bytes, Offset: first, Length: second - first}, true
		}
	}
	return Field{}, false
}

// index recognizes raw[N].
func (in *inferrer) index(x ast.Expr) (int, bool) {
	idx, ok := x.(*ast.IndexExpr)
	if !ok {
		return 0, false
	}
	if id, ok := idx.X.(*ast.Ident); !ok || id.Name != in.raw {
		return 0, false
	}
	return constInt(idx.Index, in.consts)
}

// byteList recognizes []byte{raw[N], raw[N+1], ...}.
func (in *inferrer) byteList(lit *ast.CompositeLit) (Field, bool) {
	arr, ok := lit.Type.(*ast.ArrayType)
	if !ok || arr.Len != nil || len(lit.Elts) == 0 {
		return Field{}, false
	}
	if id, ok := arr.Elt.(*ast.Ident); !ok || id.Name != "byte" {
		return Field{}, false
	}
	first := 0
	for i, elt := range lit.Elts {
		off, ok := in.index(elt)
		if !ok {
			return Field{}, false
		}
		if i == 0 {
			first = off
		} else if off != first+i {
			return Field{}, false
		}
	}
	return Field{Kind: Bytes, Offset: first, Length: len(lit.Elts)}, true
}

// dropped recognizes helpers.DropFirstN(raw, N), alone or inside
// helpers.DropLastN(..., M), in a message of fixed size.
func (in *inferrer) dropped(call *ast.CallExpr) (Field, bool) {
	if in.m.VariableSize || len(call.Args) != 2 {
		return Field{}, false
	}
	last := 0
	if isHelperCall(call, "helpers", "DropLastN") {
		n, ok := constInt(call.Args[1], in.consts)
		inner, isCall := call.Args[0].(*ast.CallExpr)
		if !ok || !isCall || len(inner.Args) != 2 {
			return Field{}, false
		}
		last, call = n, inner
	}
	if !isHelperCall(call, "helpers", "DropFirstN") {
		return Field{}, false
	}
	if id, ok := call.Args[0].(*ast.Ident); !ok || id.Name != in.raw {
		return Field{}, false
	}
	first, ok := constInt(call.Args[1], in.consts)
	if !ok || in.m.Size-first-last <= 0 {
		return Field{}, false
	}
	return Field{Kind: Bytes, Offset: first, Length: in.m.Size - first - last}, true
}

func (in *inferrer) isIntLit(x ast.Expr, want int) bool {
	v, ok := constInt(x, in.consts)
	return ok && v == want
}

// constInt evaluates an integer literal, a constant in consts, or sums and
// products of them.
func constInt(x ast.Expr, consts map[string]int) (int, bool) {
	switch e := x.(type) {
	case *ast.Ident:
		v, ok := consts[e.Name]
		return v, ok
	case *ast.BasicLit:
		if e.Kind != token.INT {
			return 0, false
		}
		v, err := strconv.ParseInt(e.Value, 0, 32)
		return int(v), err == nil
	case *ast.ParenExpr:
		return constInt(e.X, consts)
	case *ast.BinaryExpr:
		a, ok1 := constInt(e.X, consts)
		b, ok2 := constInt(e.Y, consts)
		if !ok1 || !ok2 {
			return 0, false
		}
		switch e.Op {
		case token.ADD:
			return a + b, true
		case token.SUB:
			return a - b, true
		case token.MUL:
			return a * b, true
		}
	}
	return 0, false
}

// Verification: a layout is run against the Go type on generated values.

const (
	verifyTrials    = 96
	verifyMinPasses = 8
)

func seededRand(name string) *rand.Rand {
	h := fnv.New64a()
	_, _ = h.Write([]byte(name))
	return rand.New(rand.NewSource(int64(h.Sum64()))) //nolint:gosec // reproducible test values, not secrets
}

// verifyParse reports whether Decode agrees with the class's own Parse on
// every generated cargo Parse accepts, and that it accepts enough of them.
func verifyParse(c *messages.Class, m Message) bool {
	rng := seededRand(m.Name)
	passes := 0
	for trial := 0; trial < verifyTrials; trial++ {
		cargo := randomCargo(m, rng, trial%2 == 0)
		inst, err := c.New()
		if err != nil {
			return false
		}
		if !safely(func() error { return inst.Parse(cargo) }) {
			continue
		}
		decoded, err := Decode(m, cargo)
		if err != nil {
			return false
		}
		got, ok := fieldValues(m, inst)
		if !ok {
			return false
		}
		for _, f := range m.Fields {
			if !sameValue(decoded[f.Name], got[f.Name]) {
				return false
			}
		}
		passes++
	}
	return passes >= verifyMinPasses
}

// randomCargo fills a cargo of m's size: small values when tame, which a
// Parse that validates is likelier to accept, and text in the string fields.
func randomCargo(m Message, rng *rand.Rand, tame bool) []byte {
	cargo := make([]byte, m.Size)
	for i := range cargo {
		if tame {
			cargo[i] = byte(rng.Intn(3))
		} else {
			cargo[i] = byte(rng.Intn(256))
		}
	}
	for _, f := range m.Fields {
		if f.Kind != String || f.Offset+f.Length > len(cargo) {
			continue
		}
		text := randomText(rng, f.Length)
		region := cargo[f.Offset : f.Offset+f.Length]
		for i := range region {
			region[i] = 0
		}
		copy(region, text)
	}
	return cargo
}

func randomText(rng *rand.Rand, max int) string {
	if max <= 0 {
		return ""
	}
	b := make([]byte, rng.Intn(max+1))
	for i := range b {
		b[i] = byte('a' + rng.Intn(26))
	}
	return string(b)
}

// safely runs f, reporting whether it returned nil without panicking.
func safely(f func() error) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	return f() == nil
}

// fieldValues reads the layout's fields out of a message instance, as Decode
// would return them.
func fieldValues(m Message, inst messages.Message) (map[string]interface{}, bool) {
	v := reflect.ValueOf(inst).Elem()
	out := map[string]interface{}{}
	for _, f := range m.Fields {
		fv := v.FieldByName(f.Name)
		if !fv.IsValid() {
			return nil, false
		}
		val, ok := fieldValue(f.Kind, fv)
		if !ok {
			return nil, false
		}
		out[f.Name] = val
	}
	return out, true
}

func fieldValue(kind Kind, fv reflect.Value) (interface{}, bool) {
	if fv.Kind() == reflect.Ptr && fv.Type() != reflect.TypeOf((*big.Int)(nil)) {
		if fv.IsNil() {
			return nil, false
		}
		fv = fv.Elem()
	}
	switch kind {
	case U8, I8, U16, U32, I32:
		return integerValue(fv)
	case U64:
		return bigValue(fv)
	}
	want, ok := map[Kind]reflect.Kind{Bool: reflect.Bool, BoolOne: reflect.Bool, F32: reflect.Float32, String: reflect.String, Bytes: reflect.Slice}[kind]
	if !ok || fv.Kind() != want {
		return nil, false
	}
	switch want {
	case reflect.Bool:
		return fv.Bool(), true
	case reflect.Float32:
		return float32(fv.Float()), true
	case reflect.String:
		return fv.String(), true
	}
	if fv.Type().Elem().Kind() != reflect.Uint8 {
		return nil, false
	}
	return fv.Bytes(), true
}

func integerValue(fv reflect.Value) (interface{}, bool) {
	switch fv.Kind() {
	case reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Int:
		return fv.Int(), true
	case reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return int64(fv.Uint()), true
	}
	return nil, false
}

func bigValue(fv reflect.Value) (interface{}, bool) {
	if b, ok := fv.Interface().(*big.Int); ok {
		return b, b != nil
	}
	if fv.Kind() == reflect.Int64 {
		return big.NewInt(fv.Int()), true
	}
	return nil, false
}

func sameValue(a, b interface{}) bool {
	switch x := a.(type) {
	case float32:
		y, ok := b.(float32)
		return ok && math.Float32bits(x) == math.Float32bits(y)
	case *big.Int:
		y, ok := b.(*big.Int)
		return ok && x.Cmp(y) == 0
	case []byte:
		y, ok := b.([]byte)
		return ok && bytes.Equal(x, y)
	default:
		return a == b
	}
}

// verifyEncode checks that Encode builds the cargo the class's own
// constructor builds, from the fields that constructor set, on every set of
// generated arguments it accepts. It returns what is wrong, or "".
func verifyEncode(c *messages.Class, m Message) string {
	ctor, ok := widestConstructor(c)
	if !ok {
		inst, err := c.New()
		if err == nil && m.Size == 0 && len(m.Fields) == 0 && len(inst.Cargo()) == 0 {
			return ""
		}
		return "no constructor to check against"
	}
	fn := reflect.ValueOf(c.Constructors[ctor].Func)
	params := c.Params(ctor)
	rng := seededRand("encode " + m.Name)
	passes := 0
	for trial := 0; trial < verifyTrials; trial++ {
		args := make([]reflect.Value, len(params))
		for i, p := range params {
			args[i] = randomArgument(fn.Type().In(i), p.Name, m, rng, trial%2 == 0)
		}
		inst, ok := construct(fn, args)
		if !ok {
			continue
		}
		values, ok := fieldValues(m, inst)
		if !ok {
			return "the constructor (" + c.Constructors[ctor].Params + ") leaves a field unset"
		}
		encoded, err := Encode(m, values)
		if err != nil {
			return err.Error()
		}
		built := inst.Cargo()
		if len(built) != len(encoded) {
			return fmt.Sprintf("the constructor (%s) builds %d bytes", c.Constructors[ctor].Params, len(built))
		}
		for i := range built {
			if built[i] != encoded[i] {
				return fmt.Sprintf("the constructor (%s) differs at byte %d", c.Constructors[ctor].Params, i)
			}
		}
		passes++
	}
	if passes < verifyMinPasses {
		return "the constructor (" + c.Constructors[ctor].Params + ") refused the generated values"
	}
	return ""
}

// widestConstructor picks the constructor with the most parameters among
// those whose every parameter can be generated, leaving out the ones that
// take a cargo to parse.
func widestConstructor(c *messages.Class) (int, bool) {
	best, bestParams := -1, 0
	for i, ctor := range c.Constructors {
		if strings.TrimSpace(ctor.Params) == "byte[] raw" {
			continue
		}
		t := reflect.TypeOf(ctor.Func)
		usable := true
		for p := 0; p < t.NumIn(); p++ {
			if !generatable(t.In(p)) {
				usable = false
			}
		}
		if usable && t.NumIn() > bestParams {
			best, bestParams = i, t.NumIn()
		}
	}
	return best, best >= 0
}

func generatable(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Int, reflect.Bool, reflect.Float32, reflect.String:
		return true
	case reflect.Slice:
		return t.Elem().Kind() == reflect.Uint8
	}
	return false
}

func randomArgument(t reflect.Type, javaName string, m Message, rng *rand.Rand, tame bool) reflect.Value {
	v := reflect.New(t).Elem()
	field := Field{Length: -1}
	for _, f := range m.Fields {
		if f.Java == javaName {
			field = f
		}
	}
	switch t.Kind() {
	case reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Int:
		v.SetInt(rng.Int63n(integerLimit(t.Kind(), field.Kind, tame)))
	case reflect.Bool:
		v.SetBool(rng.Intn(2) == 1)
	case reflect.Float32:
		v.SetFloat(float64(float32(rng.Intn(4000)) / 8))
	case reflect.String:
		max := 8
		if field.Length >= 0 {
			max = field.Length
		}
		v.SetString(randomText(rng, max))
	case reflect.Slice:
		b := make([]byte, 0)
		for len(b) < field.Length {
			b = append(b, byte(rng.Intn(256)))
		}
		v.SetBytes(b)
	}
	return v
}

// integerLimit bounds a generated integer argument to what its field holds,
// and to small values when tame, which a constructor that validates is
// likelier to accept.
func integerLimit(param reflect.Kind, field Kind, tame bool) int64 {
	switch {
	case tame || param == reflect.Int8:
		return 100
	case field == U16:
		return 1 << 16
	case field == U32:
		return 1 << 31
	}
	return 256
}

// construct calls a constructor, reporting false when it fails or panics.
func construct(fn reflect.Value, args []reflect.Value) (inst messages.Message, ok bool) {
	defer func() {
		if recover() != nil {
			inst, ok = nil, false
		}
	}()
	out := fn.Call(args)
	if len(out) == 2 && !out[1].IsNil() {
		return nil, false
	}
	if out[0].IsNil() {
		return nil, false
	}
	inst, ok = out[0].Interface().(messages.Message)
	return inst, ok
}
