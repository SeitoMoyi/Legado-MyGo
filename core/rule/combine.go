package rule

// combine runs each part of a rule and joins the lists the way the operator
// asks: "||" stops at the first list that is not empty, "%%" takes the first
// of each, then the second of each, and "&&" appends.
func combine[T any](parts []string, op string, get func(string) ([]T, error)) ([]T, error) {
	var lists [][]T
	for _, p := range parts {
		l, err := get(p)
		if err != nil {
			return nil, err
		}
		if len(l) == 0 {
			continue
		}
		lists = append(lists, l)
		if op == "||" {
			break
		}
	}
	return merge(lists, op), nil
}

func merge[T any](lists [][]T, op string) (out []T) {
	if len(lists) == 0 {
		return nil
	}
	if op == "%%" {
		for i := range lists[0] {
			for _, l := range lists {
				if i < len(l) {
					out = append(out, l[i])
				}
			}
		}
		return out
	}
	for _, l := range lists {
		out = append(out, l...)
	}
	return out
}

var listOps = []string{"&&", "||", "%%"}
