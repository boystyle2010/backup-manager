package engine

import (
	"archive/tar"
	"io"
)

type tarW struct{ *tar.Writer }

func newTarW(w io.Writer) *tarW { return &tarW{tar.NewWriter(w)} }

func (w *tarW) file(name string) {
	w.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Typeflag: tar.TypeReg, Size: 1})
	w.Write([]byte("x"))
}
func (w *tarW) link(name, target string) {
	w.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeSymlink, Linkname: target})
}
func (w *tarW) hard(name, target string) {
	w.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeLink, Linkname: target})
}
