package pattern

import (
	"regexp"
	"regexp/syntax"
	"sync"
)

func Whole(source string) (*regexp.Regexp, error) {
	if _, err := syntax.Parse(source, syntax.Perl); err != nil {
		return nil, err
	}
	return regexp.Compile(`\A(?:` + source + `)\z`)
}

func Inside(source string) (*regexp.Regexp, error) { return regexp.Compile(source) }

var written sync.Map

func Written(source string) (*regexp.Regexp, error) {
	if re, ok := written.Load(source); ok {
		return re.(*regexp.Regexp), nil
	}
	re, err := Whole(source)
	if err == nil {
		written.Store(source, re)
	}
	return re, err
}
