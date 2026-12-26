package harness

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"runtime"
	"strconv"
	"strings"
)

const (
	casesPipe   = 3
	answersPipe = 4
)

func Serve(functions ...reflect.Value) {
	in, out := os.NewFile(casesPipe, "cases"), os.NewFile(answersPipe, "answers")
	answers := bufio.NewWriter(out)
	err := serve(functions, bufio.NewReader(in), answers)
	if err != nil {
		fmt.Fprintf(answers, "fault %q\n", err.Error())
	}
	if answers.Flush() != nil || err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func serve(functions []reflect.Value, in *bufio.Reader, answers io.Writer) error {
	for n := 0; ; n++ {
		line, err := in.ReadString('\n')
		if err != nil {
			return fmt.Errorf("reading case %d: %w", n, err)
		}
		words := strings.Fields(line)
		if len(words) == 1 && words[0] == "end" {
			_, err := fmt.Fprintf(answers, "end %d\n", n)
			return err
		}
		if len(words) == 0 {
			return fmt.Errorf("case %d is empty", n)
		}
		index, err := strconv.Atoi(words[0])
		if err != nil || index < 0 || index >= len(functions) {
			return fmt.Errorf("case %d names function %q of %d", n, words[0], len(functions))
		}
		args, err := arguments(functions[index].Type(), words[1:])
		if err != nil {
			return fmt.Errorf("case %d: %w", n, err)
		}
		if _, err := fmt.Fprintf(answers, "%d %s\n", n, answer(functions[index], args)); err != nil {
			return err
		}
	}
}

func arguments(function reflect.Type, words []string) ([]reflect.Value, error) {
	args := make([]reflect.Value, function.NumIn())
	if len(args) != len(words) {
		return nil, fmt.Errorf("%d values for %d parameters", len(words), len(args))
	}
	for i, word := range words {
		v := reflect.New(function.In(i)).Elem()
		var err error
		switch bits := v.Type().Bits; v.Kind() {
		case reflect.Bool:
			var b bool
			b, err = strconv.ParseBool(word)
			v.SetBool(b)
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			var n int64
			n, err = strconv.ParseInt(word, 10, bits())
			v.SetInt(n)
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			var n uint64
			n, err = strconv.ParseUint(word, 10, bits())
			v.SetUint(n)
		default:
			err = errors.New("no value of this type can be given")
		}
		if err != nil {
			return nil, fmt.Errorf("parameter %d of type %s: %w", i, v.Type(), err)
		}
		args[i] = v
	}
	return args, nil
}

func answer(function reflect.Value, args []reflect.Value) (text string) {
	defer func() {
		if text != "" {
			return
		}
		if fault, ok := recover().(runtime.Error); ok {
			text = "panic runtime " + strconv.Quote(fault.Error())
			return
		}
		text = "panic called"
	}()
	result := function.Call(args)[0]
	switch result.Kind() {
	case reflect.Bool:
		return "value bool " + strconv.FormatBool(result.Bool())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return "value " + result.Kind().String() + " " + strconv.FormatInt(result.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "value " + result.Kind().String() + " " + strconv.FormatUint(result.Uint(), 10)
	}
	return "value " + result.Kind().String()
}
