package journal

// ReplayRaw is the recovery read over a journal that full Replay refuses. It
// keeps the last valid projection, skips the inconsistent row, and continues
// so a later recovery row remains visible. The returned error is the first
// row that full Replay would have rejected.
func ReplayRaw(events []Event) (*State, error) {
	return ReplayRawFrom(nil, events)
}

// ReplayRawFrom is ReplayRaw over a snapshot and a tail.
func ReplayRawFrom(base *State, events []Event) (*State, error) {
	st := base.clone()
	if st == nil {
		st = &State{}
	}
	var first error
	for _, ev := range events {
		next := st.clone()
		if err := next.apply(ev); err != nil {
			if first == nil {
				first = err
			}
			st.touch(ev)
			continue
		}
		st = next
	}
	st.ReplayFailed = st.ReplayFailed || first != nil
	return st, first
}
