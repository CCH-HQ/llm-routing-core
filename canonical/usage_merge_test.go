package canonical

import (
	"reflect"
	"testing"
)

func usageWithField(i int, v int64) Usage {
	var u Usage
	reflect.ValueOf(&u).Elem().Field(i).SetInt(v)
	return u
}

func TestUsageMerge_CoversEveryField(t *testing.T) {
	typ := reflect.TypeOf(Usage{})
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		if field.Type.Kind() != reflect.Int64 {
			t.Fatalf("Usage.%s 必须是 int64", field.Name)
		}
		small, big := usageWithField(i, 3), usageWithField(i, 5)
		if got := reflect.ValueOf(MaxUsage(small, big)).Field(i).Int(); got != 5 {
			t.Fatalf("MaxUsage 未覆盖 %s:got %d", field.Name, got)
		}
		if got := reflect.ValueOf(MaxUsage(big, small)).Field(i).Int(); got != 5 {
			t.Fatalf("MaxUsage 未覆盖 %s(反序):got %d", field.Name, got)
		}
		if got := reflect.ValueOf(SumUsage(small, big)).Field(i).Int(); got != 8 {
			t.Fatalf("SumUsage 未覆盖 %s:got %d", field.Name, got)
		}
		if got := reflect.ValueOf(SubUsage(big, small)).Field(i).Int(); got != 2 {
			t.Fatalf("SubUsage 未覆盖 %s:got %d", field.Name, got)
		}
		if small.IsZero() {
			t.Fatalf("IsZero 未覆盖 %s", field.Name)
		}
	}
	if !(Usage{}).IsZero() {
		t.Fatal("零值 Usage 应 IsZero")
	}
}

func TestUsage_AddImageOutput(t *testing.T) {
	var u Usage
	u.AddImageOutput(ImageOutputFact{Count: 1, LongestEdge: 512})
	u.AddImageOutput(ImageOutputFact{Count: 2, Width: 1024, Height: 1024, Quality: "high"})
	u.AddImageOutput(ImageOutputFact{Count: 1, Width: 1792, Height: 1024, Quality: "hd"})
	u.AddImageOutput(ImageOutputFact{Count: 1, LongestEdge: 4096, Quality: "standard"})
	u.AddImageOutput(ImageOutputFact{Count: 3, Quality: "low"})
	u.AddImageOutput(ImageOutputFact{Count: 0, LongestEdge: 1024})
	want := Usage{
		ImageOutputCount: 8, ImageOutputCount512px: 1, ImageOutputCount1024px: 2, ImageOutputCount2048px: 1, ImageOutputCount4096px: 1,
		ImageOutputCountHigh: 2, ImageOutputCount1024pxHigh: 2,
		ImageOutputCountHD: 1, ImageOutputCount2048pxHD: 1,
		ImageOutputCountLow: 3,

		ImageOutputMegapixelMillis: 2*1049 + 1836,
	}
	if u != want {
		t.Fatalf("AddImageOutput = %+v, want %+v", u, want)
	}
}
