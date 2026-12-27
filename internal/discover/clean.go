package discover

import "reflect"

func (o *Outcome) Clean(clean func(string) string) {
	cleanSaid(reflect.ValueOf(o).Elem(), false, clean)
}

func cleanSaid(v reflect.Value, said bool, clean func(string) string) {
	if v.CanAddr() && v.CanInterface() {
		if seen, ok := reflect.TypeAssert[*Observed](v.Addr()); ok {
			seen.clean(clean)
			return
		}
	}
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			cleanSaid(v.Elem(), said, clean)
		}
	case reflect.Slice:
		for i := range v.Len() {
			cleanSaid(v.Index(i), said, clean)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if field := v.Type().Field(i); field.IsExported() {
				cleanSaid(v.Field(i), field.Tag.Get("said") == "app", clean)
			}
		}
	case reflect.String:
		if said {
			v.SetString(clean(v.String()))
		}
	}
}

func (o *Observed) clean(clean func(string) string) {
	for i := range o.Values {
		o.Values[i].whole = clean(o.Values[i].whole)
	}
	for i, text := range o.Shown(observedBytes) {
		o.Values[i].Value = text
	}
}
