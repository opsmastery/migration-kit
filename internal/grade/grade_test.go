package grade

import (
	"math"
	"testing"

	"github.com/opsmastery/migration-kit/internal/ir"
)

func TestWorst(t *testing.T) {
	cases := []struct {
		in   []ir.Grade
		want ir.Grade
	}{
		{[]ir.Grade{ir.GradeExact}, ir.GradeExact},
		{[]ir.Grade{ir.GradeExact, ir.GradeApproximate}, ir.GradeApproximate},
		{[]ir.Grade{ir.GradeApproximate, ir.GradeExact, ir.GradeManual}, ir.GradeManual},
		{[]ir.Grade{ir.GradeManual, ir.GradeExact}, ir.GradeManual},
	}
	for _, c := range cases {
		got, err := Worst(c.in...)
		if err != nil || got != c.want {
			t.Errorf("Worst(%v) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
}

func TestWorstRejects(t *testing.T) {
	if _, err := Worst(); err == nil {
		t.Error("empty input should fail")
	}
	if _, err := Worst(ir.GradeExact, ir.GradeRetire); err == nil {
		t.Error("retire should be rejected")
	}
	if _, err := Worst("nonsense"); err == nil {
		t.Error("unknown grade should be rejected")
	}
}

func mk(gs ...ir.Grade) []ir.Asset {
	out := make([]ir.Asset, len(gs))
	for i, g := range gs {
		out[i] = ir.Asset{ID: string(rune('a' + i)), Grade: g}
	}
	return out
}

func TestSummarize(t *testing.T) {
	c, err := Summarize(mk(
		ir.GradeExact, ir.GradeExact, ir.GradeApproximate, ir.GradeManual, ir.GradeRetire, ir.GradeRetire,
	))
	if err != nil {
		t.Fatal(err)
	}
	if c.Total != 6 || c.Exact != 2 || c.Approximate != 1 || c.Manual != 1 || c.Retire != 2 {
		t.Errorf("unexpected counts: %+v", c)
	}
	// 3 automatic out of 4 migrated (retired excluded).
	if math.Abs(c.AutoShare-0.75) > 1e-9 {
		t.Errorf("AutoShare = %v, want 0.75", c.AutoShare)
	}
}

func TestSummarizeEdgeCases(t *testing.T) {
	c, err := Summarize(nil)
	if err != nil || c.Total != 0 || c.AutoShare != 0 {
		t.Errorf("empty estate: %+v, %v", c, err)
	}
	c, err = Summarize(mk(ir.GradeRetire))
	if err != nil || c.AutoShare != 0 {
		t.Errorf("all retired: %+v, %v", c, err)
	}
	if _, err := Summarize(mk(ir.GradeExact, "")); err == nil {
		t.Error("ungraded asset must be an error")
	}
}
