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

type Function struct {
	Call    reflect.Value
	In, Out string
}

type function struct {
	call    reflect.Value
	in, out [][]int
}

var errGiven = errors.New("an error given by the caller")

func Serve(functions ...Function) {
	in, out := os.NewFile(casesPipe, "cases"), os.NewFile(answersPipe, "answers")
	answers := bufio.NewWriter(out)
	known, err := readAll(functions)
	if err == nil {
		err = serve(known, bufio.NewReader(in), answers)
	}
	if err != nil {
		fmt.Fprintf(answers, "fault %q\n", err.Error())
	}
	if answers.Flush() != nil || err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func readAll(functions []Function) ([]function, error) {
	out := make([]function, len(functions))
	for i, f := range functions {
		in, inErr := paths(f.In)
		results, outErr := paths(f.Out)
		if err := errors.Join(inErr, outErr); err != nil {
			return nil, fmt.Errorf("function %d: %w", i, err)
		}
		out[i] = function{f.Call, in, results}
	}
	return out, nil
}

func paths(text string) ([][]int, error) {
	var out [][]int
	for place := range strings.FieldsSeq(text) {
		var path []int
		for step := range strings.SplitSeq(place, ".") {
			n, err := strconv.Atoi(step)
			if err != nil {
				return nil, err
			}
			path = append(path, n)
		}
		out = append(out, path)
	}
	return out, nil
}

func serve(functions []function, in *bufio.Reader, answers io.Writer) error {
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
		args, err := arguments(functions[index], words[1:])
		if err != nil {
			return fmt.Errorf("case %d: %w", n, err)
		}
		if _, err := fmt.Fprintf(answers, "%d %s\n", n, answer(functions[index], args)); err != nil {
			return err
		}
	}
}

func arguments(f function, words []string) ([]reflect.Value, error) {
	if len(f.in) != len(words) {
		return nil, fmt.Errorf("%d values for %d places", len(words), len(f.in))
	}
	args := make([]reflect.Value, f.call.Type().NumIn())
	for i := range args {
		args[i] = reflect.New(f.call.Type().In(i)).Elem()
	}
	for i, word := range words {
		v, there := part(args[f.in[i][0]], f.in[i][1:])
		if !there {
			if word != "0" && word != "false" {
				return nil, fmt.Errorf("place %d is %s within a nil pointer", i, word)
			}
			continue
		}
		if err := set(reflect.NewAt(v.Type(), v.Addr().UnsafePointer()).Elem(), word); err != nil {
			return nil, fmt.Errorf("place %d of type %s: %w", i, v.Type(), err)
		}
	}
	return args, nil
}

func part(v reflect.Value, path []int) (reflect.Value, bool) {
	for _, field := range path {
		if v.Kind() == reflect.Pointer {
			if v.IsNil() {
				return reflect.Value{}, false
			}
			v = v.Elem()
		}
		v = v.Field(field)
	}
	return v, true
}

func set(v reflect.Value, word string) error {
	switch v.Kind() {
	case reflect.Bool:
		b, err := strconv.ParseBool(word)
		v.SetBool(b)
		return err
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(word, 10, v.Type().Bits())
		v.SetInt(n)
		return err
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(word, 10, v.Type().Bits())
		v.SetUint(n)
		return err
	case reflect.Pointer, reflect.Interface:
		there, err := strconv.ParseBool(word)
		if err != nil || !there {
			return err
		}
		if v.Kind() == reflect.Pointer {
			v.Set(reflect.New(v.Type().Elem()))
		} else {
			v.Set(reflect.ValueOf(errGiven))
		}
		return nil
	}
	return errors.New("no value of this type can be given")
}

func answer(f function, args []reflect.Value) (text string) {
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
	outcomes := append(f.call.Call(args), args...)
	words := []string{"values"}
	for _, path := range f.out {
		words = append(words, shown(f, outcomes, path))
	}
	return strings.Join(words, " ")
}

func shown(f function, outcomes []reflect.Value, path []int) string {
	v, there := part(outcomes[path[0]], path[1:])
	if !there {
		of := f.call.Type().In(path[0] - f.call.Type().NumOut()).Elem()
		v = reflect.Zero(of)
		v, _ = part(v, path[1:])
	}
	switch v.Kind() {
	case reflect.Bool:
		return "bool " + strconv.FormatBool(v.Bool())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Kind().String() + " " + strconv.FormatInt(v.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return v.Kind().String() + " " + strconv.FormatUint(v.Uint(), 10)
	case reflect.Interface:
		return "error " + strconv.FormatBool(!v.IsNil())
	}
	return v.Kind().String() + " unread"
}
