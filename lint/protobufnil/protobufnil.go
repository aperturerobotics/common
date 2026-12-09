// Package protobufnil provides a golangci-lint module plugin that forbids
// comparing protobuf-go-lite sub-message fields against nil.
//
// In protobuf3, a nil sub-message field and a zero-valued sub-message field
// can round-trip interchangeably across wire and JSON codecs, so comparing a
// message's sub-message field or getter against nil cannot reliably determine
// presence. Ordinary Go variables (such as database lookups returning nil on
// miss), oneof variant getters (which carry explicit wire presence),
// google.protobuf.Timestamp fields, and the initialization pattern that
// replaces a nil pointer with an empty message are permitted:
//
//	if msg.GetSub() == nil {
//		msg.Sub = &Sub{}
//	}
package protobufnil

import (
	"go/ast"
	"go/token"
	"go/types"
	"strings"

	"github.com/golangci/plugin-module-register/register"
	"golang.org/x/tools/go/analysis"
)

func init() {
	register.Plugin("protobufnil", New)
}

type plugin struct{}

// New constructs the plugin.
func New(_ any) (register.LinterPlugin, error) {
	return &plugin{}, nil
}

// BuildAnalyzers returns the analysis passes.
func (p *plugin) BuildAnalyzers() ([]*analysis.Analyzer, error) {
	return []*analysis.Analyzer{{
		Name: "protobufnil",
		Doc:  "forbids nil comparisons on protobuf-go-lite sub-message fields (nil and empty messages are indistinguishable in protobuf3)",
		Run:  run,
	}}, nil
}

// GetLoadMode returns the load mode (type info is required).
func (p *plugin) GetLoadMode() string {
	return register.LoadModeTypesInfo
}

// protoMessageStruct returns the underlying *types.Struct when expr has a
// pointer type to a struct declared in a generated .pb.go file that implements
// protobuf_go_lite.Message.
func protoMessageStruct(pass *analysis.Pass, expr ast.Expr) (*types.Named, *types.Struct) {
	tv, ok := pass.TypesInfo.Types[expr]
	if !ok {
		return nil, nil
	}
	return protoMessageTypeStruct(pass, tv.Type)
}

// protoMessageTypeStruct returns the underlying *types.Named and *types.Struct
// for a protobuf-go-lite generated message pointer type.
func protoMessageTypeStruct(pass *analysis.Pass, typ types.Type) (*types.Named, *types.Struct) {
	ptr, ok := typ.(*types.Pointer)
	if !ok {
		return nil, nil
	}
	named, ok := types.Unalias(ptr.Elem()).(*types.Named)
	if !ok {
		return nil, nil
	}
	st, ok := named.Underlying().(*types.Struct)
	if !ok {
		return nil, nil
	}
	if !types.Implements(ptr, msgIface) {
		return nil, nil
	}
	pos := named.Obj().Pos()
	if !pos.IsValid() {
		return nil, nil
	}
	if !strings.HasSuffix(pass.Fset.Position(pos).Filename, ".pb.go") {
		return nil, nil
	}
	return named, st
}

// isKnownTimestamp reports whether named is google.protobuf.Timestamp from
// protobuf-go-lite, which represents an unset point in time as nil.
func isKnownTimestamp(named *types.Named) bool {
	if named == nil || named.Obj() == nil || named.Obj().Name() != "Timestamp" {
		return false
	}
	pkg := named.Obj().Pkg()
	if pkg == nil {
		return false
	}
	return pkg.Path() == "timestamppb" || strings.HasSuffix(pkg.Path(), "/timestamppb")
}

// protoSubMessageField reports whether expr directly reads a non-oneof,
// non-Timestamp protobuf sub-message field from a protobuf message pointer
// (either outer.Field or outer.GetField()).
func protoSubMessageField(pass *analysis.Pass, expr ast.Expr) bool {
	// Reject non-protobuf expressions and well-known Timestamp pointers.
	named, _ := protoMessageStruct(pass, expr)
	if named == nil || isKnownTimestamp(named) {
		return false
	}

	// Match direct struct field selection on a protobuf message pointer.
	if sel, ok := expr.(*ast.SelectorExpr); ok {
		_, parentStruct := protoMessageStruct(pass, sel.X)
		if parentStruct == nil {
			return false
		}
		return structHasProtoField(pass, parentStruct, sel.Sel.Name)
	}

	// Match zero-argument generated Get<Field>() calls backed by a concrete
	// message field on the parent struct (excluding oneof variant getters).
	call, ok := expr.(*ast.CallExpr)
	if !ok || len(call.Args) != 0 {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || !strings.HasPrefix(sel.Sel.Name, "Get") {
		return false
	}
	_, parentStruct := protoMessageStruct(pass, sel.X)
	if parentStruct == nil {
		return false
	}
	fieldName := strings.TrimPrefix(sel.Sel.Name, "Get")
	return structHasProtoField(pass, parentStruct, fieldName)
}

// structHasProtoField reports whether st declares a field named fieldName
// whose type is a generated protobuf message pointer.
func structHasProtoField(pass *analysis.Pass, st *types.Struct, fieldName string) bool {
	for i := range st.NumFields() {
		f := st.Field(i)
		if f.Name() != fieldName {
			continue
		}
		named, _ := protoMessageTypeStruct(pass, f.Type())
		return named != nil && !isKnownTimestamp(named)
	}
	return false
}

// initBoundSubMessage reports whether ident is bound in ifStmt.Init to a
// protobuf sub-message field expression (e.g. if sub := msg.GetSub(); sub != nil).
func initBoundSubMessage(pass *analysis.Pass, ifStmt *ast.IfStmt, expr ast.Expr) bool {
	if ifStmt == nil || ifStmt.Init == nil {
		return false
	}
	id, ok := expr.(*ast.Ident)
	if !ok {
		return false
	}
	assign, ok := ifStmt.Init.(*ast.AssignStmt)
	if !ok || assign.Tok != token.DEFINE {
		return false
	}
	for i, lhs := range assign.Lhs {
		lhsID, ok := lhs.(*ast.Ident)
		if !ok || lhsID.Name != id.Name || i >= len(assign.Rhs) {
			continue
		}
		return protoSubMessageField(pass, assign.Rhs[i])
	}
	return false
}

// msgIface is the protobuf_go_lite.Message interface type, described
// structurally so the plugin does not need the runtime package as a type
// identity anchor.
var msgIface = func() *types.Interface {
	pkg := types.NewPackage("github.com/aperturerobotics/protobuf-go-lite", "protobuf_go_lite")
	sig := func(params, results *types.Tuple) *types.Signature {
		return types.NewSignatureType(nil, nil, nil, params, results, false)
	}
	v := func(name string, t types.Type) *types.Var {
		return types.NewVar(token.NoPos, pkg, name, t)
	}
	m := func(name string, sig *types.Signature) *types.Func {
		return types.NewFunc(token.NoPos, pkg, name, sig)
	}
	bytes := types.NewSlice(types.Typ[types.Byte])
	errType := types.Universe.Lookup("error").Type()
	methods := []*types.Func{
		m("SizeVT", sig(nil, types.NewTuple(v("", types.Typ[types.Int])))),
		m("MarshalVT", sig(nil, types.NewTuple(v("", bytes), v("", errType)))),
		m("UnmarshalVT", sig(
			types.NewTuple(v("data", bytes)),
			types.NewTuple(v("", errType)),
		)),
		m("Reset", sig(nil, nil)),
	}
	iface := types.NewInterfaceType(methods, nil)
	iface.Complete()
	return iface
}()

// nilOperand returns the non-nil operand of a comparison against nil, if any.
func nilOperand(bin *ast.BinaryExpr) ast.Expr {
	if bin.Op != token.EQL && bin.Op != token.NEQ {
		return nil
	}
	if id, ok := bin.X.(*ast.Ident); ok && id.Name == "nil" {
		return bin.Y
	}
	if id, ok := bin.Y.(*ast.Ident); ok && id.Name == "nil" {
		return bin.X
	}
	return nil
}

func run(pass *analysis.Pass) (any, error) {
	// Map comparison conditions to their enclosing if-statements so both
	// initialization checks and init-bound sub-message reads can be recognized.
	ifConds := map[*ast.BinaryExpr]*ast.IfStmt{}
	for _, file := range pass.Files {
		ast.Inspect(file, func(n ast.Node) bool {
			ifStmt, ok := n.(*ast.IfStmt)
			if !ok {
				return true
			}
			ast.Inspect(ifStmt.Cond, func(cn ast.Node) bool {
				if bin, ok := cn.(*ast.BinaryExpr); ok {
					ifConds[bin] = ifStmt
				}
				return true
			})
			return true
		})
	}

	// Inspect every non-generated file for nil comparisons on proto sub-message fields.
	for _, file := range pass.Files {
		fname := pass.Fset.Position(file.Pos()).Filename
		if strings.HasSuffix(fname, ".pb.go") {
			continue
		}
		ast.Inspect(file, func(n ast.Node) bool {
			bin, ok := n.(*ast.BinaryExpr)
			if !ok {
				return true
			}
			operand := nilOperand(bin)
			if operand == nil {
				return true
			}
			ifStmt := ifConds[bin]
			if !protoSubMessageField(pass, operand) && !initBoundSubMessage(pass, ifStmt, operand) {
				return true
			}
			if ifStmt != nil && ifStmt.Cond == bin && bin.Op == token.EQL && initPattern(pass, ifStmt, operand) {
				return true
			}
			pass.Report(analysis.Diagnostic{
				Pos: bin.Pos(),
				Message: "comparing a protobuf sub-message field with nil: in protobuf3 nil and an empty " +
					"message can round-trip interchangeably, so this check cannot determine presence; " +
					"check a domain field, use a oneof, or use the initialization pattern (if x == nil { x = &T{} })",
			})
			return true
		})
	}
	return nil, nil
}

// initPattern reports whether the if-statement body assigns the compared
// expression to an empty message literal or new(T).
func initPattern(pass *analysis.Pass, ifStmt *ast.IfStmt, operand ast.Expr) bool {
	for _, stmt := range ifStmt.Body.List {
		assign, ok := stmt.(*ast.AssignStmt)
		if !ok {
			continue
		}
		for i, lhs := range assign.Lhs {
			if i >= len(assign.Rhs) || !sameType(pass, lhs, operand) {
				continue
			}
			if emptyMessageValue(pass, assign.Rhs[i], operand) {
				return true
			}
		}
	}
	return false
}

// emptyMessageValue reports whether the expression is &T{} or new(T) where T
// matches the type of the compared operand.
func emptyMessageValue(pass *analysis.Pass, expr, operand ast.Expr) bool {
	tv, ok := pass.TypesInfo.Types[expr]
	if !ok {
		return false
	}
	to, ok := pass.TypesInfo.Types[operand]
	if !ok {
		return false
	}
	return types.Identical(tv.Type, to.Type)
}

// sameType reports whether both expressions have the same static type.
func sameType(pass *analysis.Pass, a, b ast.Expr) bool {
	ta, ok := pass.TypesInfo.Types[a]
	if !ok {
		return false
	}
	tb, ok := pass.TypesInfo.Types[b]
	if !ok {
		return false
	}
	return types.Identical(ta.Type, tb.Type)
}
