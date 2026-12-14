package config

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/looptender/looptender/internal/billing"
)

type EnvMap struct {
	Path string
	Env  map[string]string
}

func EnvMaps(v any, path string) []EnvMap {
	var out []EnvMap
	walkEnv(reflect.ValueOf(v), path, &out)
	return out
}

var stringMap = reflect.TypeOf(map[string]string(nil))

func walkEnv(v reflect.Value, path string, out *[]EnvMap) {
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return
		}
		v = v.Elem()
	}
	switch v.Kind() {
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			walkEnv(v.Index(i), fmt.Sprintf("%s[%d].", strings.TrimSuffix(path, "."), i), out)
		}
	case reflect.Struct:
		t := v.Type()
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			name, opts, _ := strings.Cut(f.Tag.Get("yaml"), ",")
			if name == "-" {
				continue
			}
			if f.Type == stringMap && name == "env" {
				*out = append(*out, EnvMap{Path: path + "env", Env: v.Field(i).Interface().(map[string]string)})
				continue
			}
			next := path + name + "."
			if f.Anonymous || strings.Contains(opts, "inline") {
				next = path
			}
			walkEnv(v.Field(i), next, out)
		}
	}
}

func keyShapedEnv(v any, path string, add func(string, ...any)) {
	for _, m := range EnvMaps(v, path) {
		for _, name := range billing.KeyShapedNames(m.Env) {
			add("%s: %s %s", m.Path, name, KeyShapedEnvRefusal)
		}
	}
}

func CredentialLikeEnv(v any, path string) []string {
	var out []string
	for _, m := range EnvMaps(v, path) {
		for _, name := range billing.CredentialLikeNames(m.Env) {
			out = append(out, m.Path+"."+name)
		}
	}
	return out
}
