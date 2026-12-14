package config

import "testing"

func TestRitmoPNCP(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x")
	c, err := Carregar()
	if err != nil || c.PNCPReqPorSeg != 0.5 {
		t.Fatalf("padrão: %v %v", c.PNCPReqPorSeg, err)
	}
	t.Setenv("PNCP_REQ_POR_SEG", "1.5")
	if c, err = Carregar(); err != nil || c.PNCPReqPorSeg != 1.5 {
		t.Fatalf("%v %v", c.PNCPReqPorSeg, err)
	}
	for _, ruim := range []string{"0", "-1", "abc", "50"} {
		t.Setenv("PNCP_REQ_POR_SEG", ruim)
		if _, err := Carregar(); err == nil {
			t.Errorf("%q deveria ser recusado", ruim)
		}
	}
}
