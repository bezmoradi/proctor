package integrity

import "fmt"

type fullSource interface {
	Source
	lister
	modeSource
	regularReader
}

type overlaySource struct {
	base  fullSource
	files map[string][]byte
}

func Overlay(base Source, files map[string][]byte) (Source, error) {
	full, ok := base.(fullSource)
	if !ok {
		return nil, fmt.Errorf("a source of type %T can't take files in place of its own", base)
	}
	return overlaySource{base: full, files: files}, nil
}

func (o overlaySource) ReadFile(p string) ([]byte, bool, error) {
	if data, ok := o.files[p]; ok {
		return data, true, nil
	}
	return o.base.ReadFile(p)
}

func (o overlaySource) readRegular(p string) ([]byte, bool, error) {
	if data, ok := o.files[p]; ok {
		return data, true, nil
	}
	return o.base.readRegular(p)
}

func (o overlaySource) listUnder(dir string) ([]listedEntry, error) {
	return o.base.listUnder(dir)
}

func (o overlaySource) notExecutable(p string) (string, bool) {
	return o.base.notExecutable(p)
}
