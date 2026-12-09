package a

type holder struct {
	row *Outer
}

func lookup() *Outer { return nil }

func goodInit(outer *Outer) {
	// allowed: initialization pattern
	if outer.Inner == nil {
		outer.Inner = &Inner{}
	}
	if outer.GetInner() == nil {
		outer.Inner = &Inner{}
	}
	_ = outer
}

func goodTimestamp(outer *Outer) bool {
	// allowed: unset google.protobuf.Timestamp uses nil
	return outer.GetCreatedAt() == nil || outer.CreatedAt != nil
}

func goodLookupAndParam(outer *Outer, h *holder) bool {
	// allowed: Go parameter, lookup return, and non-proto struct field
	if outer == nil || h.row == nil {
		return false
	}
	row := lookup()
	return row != nil
}

func goodOneof(outer *Outer) bool {
	// allowed: oneof variant getter has explicit wire presence
	return outer.GetVariant() != nil
}

func badPlainCheck(outer *Outer) {
	if outer.Inner == nil { // want `comparing a protobuf sub-message field with nil`
		return
	}
}

func badGetterCheck(outer *Outer) bool {
	return outer.GetInner() != nil // want `comparing a protobuf sub-message field with nil`
}

func badInitBoundCheck(outer *Outer) bool {
	if sub := outer.GetInner(); sub != nil { // want `comparing a protobuf sub-message field with nil`
		return true
	}
	return false
}

func goodNonProto(n *int) bool {
	return n == nil
}
