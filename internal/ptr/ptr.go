package ptr

func Assign[T any](dst *T, src *T) {
	if src != nil {
		*dst = *src
	}
}

func Clone[T any](src *T) *T {
	if src == nil {
		return nil
	}
	return new(*src)
}
