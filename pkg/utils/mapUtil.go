package utils

// MapFromArray builds a keyed map from a slice and key extractor.
func MapFromArray[K comparable, V any](arr []V, get_key func(V) K) map[K]V {
	var m = make(map[K]V)
	if get_key == nil {
		return m
	}
	for _, v := range arr {
		m[get_key(v)] = v
	}
	return m
}
