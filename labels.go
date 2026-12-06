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

// ensureLabel returns the label of authID. The store is marked dirty only when
// a new label is assigned, so a known account never causes a rewrite of the
// data file.
func ensureLabel(s *Store, authID string) string {
	if authID == "" {
		return ""
	}
	var l string
	var known bool
	s.Read(func(st *State) { l, known = st.Labels[authID] })
	if known {
		return l
	}
	s.Touch(func(st *State) { l = labelFor(st, authID) }) // labelFor is idempotent if another caller won the race
	return l
}
