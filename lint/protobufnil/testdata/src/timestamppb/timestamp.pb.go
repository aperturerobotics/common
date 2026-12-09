package timestamppb

type Timestamp struct {
	Seconds int64
}

func (x *Timestamp) Reset()                                          {}
func (x *Timestamp) String() string                                  { return "" }
func (x *Timestamp) SizeVT() int                                     { return 0 }
func (x *Timestamp) MarshalVT() ([]byte, error)                      { return nil, nil }
func (x *Timestamp) UnmarshalVT(b []byte) error                      { return nil }
func (x *Timestamp) MarshalToSizedBufferVT(dAtA []byte) (int, error) { return 0, nil }
