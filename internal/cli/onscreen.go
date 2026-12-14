package cli

import (
	"reflect"

	"github.com/uesteibar/aeat-cli/internal/style"
)

// forScreen is a copy of v with each string in it on one line and without
// escape codes (style.Line). A result of the broker or the AEAT passes
// here before the text for people styles it: the styled output keeps the
// escape codes of the toolkit wherever they are, so a field must not bring
// them in. The JSON and the saved files keep v as it came.
func forScreen[T any](v T) T {
	out := reflect.New(reflect.TypeFor[T]()).Elem()
	copyForScreen(out, reflect.ValueOf(&v).Elem())
	return out.Interface().(T)
}

func copyForScreen(dst, src reflect.Value) {
	dst.Set(src)
	switch src.Kind() {
	case reflect.String:
		dst.SetString(style.Line(src.String()))
	case reflect.Struct:
		for i := range src.NumField() {
			if dst.Field(i).CanSet() {
				copyForScreen(dst.Field(i), src.Field(i))
			}
		}
	case reflect.Slice:
		if src.IsNil() || src.Type().Elem().Kind() == reflect.Uint8 {
			return
		}
		dst.Set(reflect.MakeSlice(src.Type(), src.Len(), src.Len()))
		for i := range src.Len() {
			copyForScreen(dst.Index(i), src.Index(i))
		}
	case reflect.Pointer:
		if src.IsNil() {
			return
		}
		dst.Set(reflect.New(src.Type().Elem()))
		copyForScreen(dst.Elem(), src.Elem())
	}
}
