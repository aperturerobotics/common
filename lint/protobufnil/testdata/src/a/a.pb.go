package a

import "timestamppb"

type Inner struct {
	Value string `protobuf:"bytes,1,opt,name=value,proto3" json:"value,omitempty"`
}

func (x *Inner) Reset()                                          {}
func (x *Inner) String() string                                  { return "" }
func (x *Inner) SizeVT() int                                     { return 0 }
func (x *Inner) MarshalVT() ([]byte, error)                      { return nil, nil }
func (x *Inner) UnmarshalVT(b []byte) error                      { return nil }
func (x *Inner) MarshalToSizedBufferVT(dAtA []byte) (int, error) { return 0, nil }

type isOuter_Body interface {
	isOuter_Body()
}

type Outer_Variant struct {
	Variant *Inner
}

func (*Outer_Variant) isOuter_Body() {}

type Outer struct {
	Inner     *Inner                 `protobuf:"bytes,1,opt,name=inner,proto3" json:"inner,omitempty"`
	Body      isOuter_Body           `protobuf_oneof:"body"`
	CreatedAt *timestamppb.Timestamp `protobuf:"bytes,2,opt,name=created_at,proto3" json:"created_at,omitempty"`
}

func (x *Outer) Reset()                                          {}
func (x *Outer) String() string                                  { return "" }
func (x *Outer) SizeVT() int                                     { return 0 }
func (x *Outer) MarshalVT() ([]byte, error)                      { return nil, nil }
func (x *Outer) UnmarshalVT(b []byte) error                      { return nil }
func (x *Outer) MarshalToSizedBufferVT(dAtA []byte) (int, error) { return 0, nil }

func (x *Outer) GetInner() *Inner {
	if x != nil {
		return x.Inner
	}
	return nil
}

func (x *Outer) GetVariant() *Inner {
	if x != nil {
		if v, ok := x.Body.(*Outer_Variant); ok {
			return v.Variant
		}
	}
	return nil
}

func (x *Outer) GetCreatedAt() *timestamppb.Timestamp {
	if x != nil {
		return x.CreatedAt
	}
	return nil
}
