package mesh

// NameIn is the name of the node under dir, "" when it has none.
func NameIn(dir string) string {
	n, err := Open(dir)
	if err != nil || n == nil {
		return ""
	}

	return n.Name
}
