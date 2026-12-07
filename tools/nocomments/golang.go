package main

import (
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
)

func goComments(src []byte) []comment {
	fset := token.NewFileSet()
	file := fset.AddFile("src.go", -1, len(src))
	var s scanner.Scanner
	s.Init(file, src, nil, scanner.ScanComments)
	var out []comment
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		if tok == token.COMMENT {
			start := file.Offset(pos)
			out = append(out, comment{start: start, end: start + len(lit)})
		}
	}
	out = withText(src, out)
	markCgoPreamble(src, out)
	return out
}

func markCgoPreamble(src []byte, cs []comment) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "src.go", src, parser.ImportsOnly|parser.ParseComments)
	if err != nil {
		return
	}
	for _, spec := range f.Imports {
		if spec.Path.Value != `"C"` {
			continue
		}
		for _, group := range []*ast.CommentGroup{spec.Doc, docOfDecl(f, spec)} {
			if group == nil {
				continue
			}
			lo, hi := fset.Position(group.Pos()).Offset, fset.Position(group.End()).Offset
			for i := range cs {
				if cs[i].start >= lo && cs[i].end <= hi {
					cs[i].required = "cgo preamble"
				}
			}
		}
	}
}

func docOfDecl(f *ast.File, spec *ast.ImportSpec) *ast.CommentGroup {
	for _, d := range f.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok || g.Tok != token.IMPORT {
			continue
		}
		for _, s := range g.Specs {
			if s == spec {
				return g.Doc
			}
		}
	}
	return nil
}
