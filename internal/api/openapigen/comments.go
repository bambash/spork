package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// comments holds what the source of the wire types says. The reflection of
// the types does not hold it: a comment is the description of a schema.
type comments struct {
	// types holds the doc comment of each type, by type name.
	types map[string]string
	// fields holds the doc comment of each field, by "Type.Field".
	fields map[string]string
	// values holds the values of the typed constants of each named string
	// type, in source order. The values make the enum of the type.
	values map[string][]string
}

// readComments parses the non-test Go files of dir. It uses the parser, and
// not the deprecated parser.ParseDir, so that the files are read in name
// order and the output does not change between runs.
func readComments(dir string) (comments, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return comments{}, fmt.Errorf("read the folder of the wire types: %w", err)
	}
	out := comments{
		types:  map[string]string{},
		fields: map[string]string{},
		values: map[string][]string{},
	}
	fset := token.NewFileSet()
	var files []*ast.File
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.ParseComments)
		if err != nil {
			return comments{}, fmt.Errorf("parse %s: %w", name, err)
		}
		files = append(files, file)
	}
	names := namesOf(files)
	for _, file := range files {
		if err := out.collect(fset, names, file); err != nil {
			return comments{}, err
		}
	}
	return out, nil
}

// collect adds the comments and the typed constants of one file.
func (c comments) collect(fset *token.FileSet, names wireNames, file *ast.File) error {
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		switch gen.Tok {
		case token.TYPE:
			for _, spec := range gen.Specs {
				c.collectType(gen, spec)
			}
		case token.CONST:
			if err := c.collectConsts(fset, names, gen); err != nil {
				return err
			}
		}
	}
	return nil
}

// collectType adds the doc comment of a type and of its fields. A type in a
// group with one spec takes the comment of the group.
func (c comments) collectType(gen *ast.GenDecl, spec ast.Spec) {
	ts, ok := spec.(*ast.TypeSpec)
	if !ok {
		return
	}
	doc := ts.Doc
	if doc == nil && len(gen.Specs) == 1 {
		doc = gen.Doc
	}
	c.types[ts.Name.Name] = textOf(doc)
	st, ok := ts.Type.(*ast.StructType)
	if !ok {
		return
	}
	for _, field := range st.Fields.List {
		for _, name := range field.Names {
			c.fields[ts.Name.Name+"."+name.Name] = textOf(field.Doc)
		}
	}
}

// wireNames holds the names of the source that decide whether a constant
// belongs to the enum of a type.
type wireNames struct {
	// texts holds the named string types.
	texts map[string]bool
	// constants holds the type of each constant that states one of them.
	constants map[string]string
}

// namesOf reads the names from every file, because a constant can stand in
// another file than its type.
func namesOf(files []*ast.File) wireNames {
	names := wireNames{texts: map[string]bool{}, constants: map[string]string{}}
	under := map[string]string{}
	declared := map[string]bool{}
	var consts []*ast.ValueSpec
	for _, file := range files {
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, spec := range gen.Specs {
				switch spec := spec.(type) {
				case *ast.TypeSpec:
					declared[spec.Name.Name] = true
					if id, ok := spec.Type.(*ast.Ident); ok {
						under[spec.Name.Name] = id.Name
					}
				case *ast.ValueSpec:
					if gen.Tok == token.CONST {
						consts = append(consts, spec)
					}
				}
			}
		}
	}
	// A declared type with a constant that states it and gives a string
	// literal is a string type. This also covers a type on a type of another
	// package, an alias and a parenthesized type, which the parser cannot
	// resolve. A type whose constants are all non-literals stays unknown.
	for _, spec := range consts {
		id, ok := spec.Type.(*ast.Ident)
		if !ok || !declared[id.Name] || !hasStringLiteral(spec) {
			continue
		}
		names.texts[id.Name] = true
	}
	// A named string type can stand on another one.
	for again := true; again; {
		again = false
		for name, base := range under {
			if !names.texts[name] && (base == "string" || names.texts[base]) {
				names.texts[name] = true
				again = true
			}
		}
	}
	for _, spec := range consts {
		if id, ok := spec.Type.(*ast.Ident); ok && names.texts[id.Name] {
			for _, name := range spec.Names {
				names.constants[name.Name] = id.Name
			}
		}
	}
	return names
}

// hasStringLiteral reports whether a spec gives a string literal as a value.
func hasStringLiteral(spec *ast.ValueSpec) bool {
	for _, value := range spec.Values {
		if lit, ok := value.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			return true
		}
	}
	return false
}

// typeOf returns the named string type of the constants of a spec, or "". A
// spec without a type takes it from a conversion or from another constant in
// its value. A selector names something of another package, so its name is
// not read. A call of another package, such as o.State(x) or unsafe.Sizeof(x),
// has its own type. A comparison is a boolean.
func (n wireNames) typeOf(spec *ast.ValueSpec) string {
	if spec.Type != nil {
		if id, ok := spec.Type.(*ast.Ident); ok && n.texts[id.Name] {
			return id.Name
		}
		return ""
	}
	found := ""
	for _, value := range spec.Values {
		ast.Inspect(value, func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.SelectorExpr:
				return false
			case *ast.BinaryExpr:
				return !isComparison(node.Op)
			case *ast.CallExpr:
				if _, ok := node.Fun.(*ast.SelectorExpr); ok {
					return false
				}
				fn, ok := node.Fun.(*ast.Ident)
				return !ok || n.texts[fn.Name]
			case *ast.Ident:
				if n.texts[node.Name] {
					found = node.Name
				} else if t := n.constants[node.Name]; t != "" {
					found = t
				}
			}
			return true
		})
	}
	return found
}

// isComparison reports whether an operator compares two values. Its result is
// a boolean, whatever the operands are.
func isComparison(op token.Token) bool {
	switch op {
	case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
		return true
	}
	return false
}

// collectConsts adds the values of the constants of a named string type, such
// as InstanceQueued InstanceState = "queued". A constant of such a type in
// another form is an error: its value would be missing from the enum. Other
// constants are not part of a schema.
func (c comments) collectConsts(fset *token.FileSet, names wireNames, gen *ast.GenDecl) error {
	above := ""
	for _, s := range gen.Specs {
		spec, ok := s.(*ast.ValueSpec)
		if !ok {
			continue
		}
		// A constant with no type and no value repeats the one above it.
		repeats := spec.Type == nil && len(spec.Values) == 0
		if !repeats {
			above = names.typeOf(spec)
		}
		if above == "" {
			continue
		}
		for i, name := range spec.Names {
			if name.Name == "_" {
				continue
			}
			value, ok := plainText(spec, i)
			if !ok {
				return fmt.Errorf("%s: the constant %s of the type %s cannot go into the enum: write it as %s %s = \"value\"",
					fset.Position(name.Pos()), name.Name, above, name.Name, above)
			}
			c.values[above] = append(c.values[above], value)
		}
	}
	return nil
}

// plainText returns the value of the constant i of a spec that states its
// type and gives a string literal.
func plainText(spec *ast.ValueSpec, i int) (string, bool) {
	if spec.Type == nil || i >= len(spec.Values) {
		return "", false
	}
	lit, ok := spec.Values[i].(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	value, err := strconv.Unquote(lit.Value)
	return value, err == nil
}

// textOf is the text of a comment group as one line of words. A nil group
// has no text.
func textOf(group *ast.CommentGroup) string {
	if group == nil {
		return ""
	}
	return strings.Join(strings.Fields(group.Text()), " ")
}
