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
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.ParseComments)
		if err != nil {
			return comments{}, fmt.Errorf("parse %s: %w", name, err)
		}
		out.collect(file)
	}
	return out, nil
}

// collect adds the comments and the typed constants of one file.
func (c comments) collect(file *ast.File) {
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
			for _, spec := range gen.Specs {
				c.collectConst(spec)
			}
		}
	}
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

// collectConst adds the value of a constant that states a named string type,
// such as InstanceQueued InstanceState = "queued". Other constants are not
// part of a schema.
func (c comments) collectConst(spec ast.Spec) {
	vs, ok := spec.(*ast.ValueSpec)
	if !ok || vs.Type == nil || len(vs.Values) == 0 {
		return
	}
	typ, ok := vs.Type.(*ast.Ident)
	if !ok {
		return
	}
	lit, ok := vs.Values[0].(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return
	}
	value, err := strconv.Unquote(lit.Value)
	if err != nil {
		return
	}
	c.values[typ.Name] = append(c.values[typ.Name], value)
}

// textOf is the text of a comment group as one line of words. A nil group
// has no text.
func textOf(group *ast.CommentGroup) string {
	if group == nil {
		return ""
	}
	return strings.Join(strings.Fields(group.Text()), " ")
}
