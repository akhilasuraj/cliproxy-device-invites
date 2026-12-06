package main

// labelFor returns the label of an account (AuthID), assigning the next free
// one (A..Z, AA, AB, ...) when it is new. An empty AuthID gets no label.
// The caller holds the store lock (use inside Touch/Update/Read).
func labelFor(st *State, authID string) string {
	if authID == "" {
		return ""
	}
	if l, ok := st.Labels[authID]; ok {
		return l
	}
	st.init()
	l := labelName(len(st.Labels))
	st.Labels[authID] = l
	return l
}

// labelName converts 0 -> A, 25 -> Z, 26 -> AA (bijective base 26).
func labelName(n int) string {
	var b []byte
	for n++; n > 0; n = (n - 1) / 26 {
		b = append([]byte{byte('A' + (n-1)%26)}, b...)
	}
	return string(b)
}
