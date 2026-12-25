package execauth

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/xy200303/runbox/internal/auth"
	"github.com/xy200303/runbox/internal/identity"
)

func TestMintAndVerify(t *testing.T) {
	signer, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := NewVerifier(signer.PublicKeyHex(), "ctr_shared_1", "multi")
	if err != nil {
		t.Fatal(err)
	}
	sub := strings.Repeat("a", 64)
	raw, err := signer.Mint(Claims{
		RegisteredClaims: jwt.RegisteredClaims{Subject: sub},
		ContainerID:      "ctr_shared_1",
		TenantMode:       "multi",
		Namespace:        "acme",
		UID:              20042,
		Permissions:      []string{auth.Read, auth.Write, auth.Execute},
	}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	ctx, tok, claims, err := verifier.Verify(context.Background(), raw)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if !tok.Has(auth.Execute) || !tok.Allows("acme") || tok.Allows("other") {
		t.Fatalf("unexpected token grant: %+v", tok)
	}
	if claims.UID != 20042 {
		t.Fatalf("expected UID 20042, got %d", claims.UID)
	}
	caller, ok := identity.Verified(ctx)
	if !ok || caller.Key() != sub || caller.Namespace() != "acme" || caller.UID() != 20042 {
		t.Fatalf("unexpected delegated caller: ok=%v key=%s ns=%s uid=%d", ok, caller.Key(), caller.Namespace(), caller.UID())
	}

	otherContainer, err := NewVerifier(signer.PublicKeyHex(), "ctr_other", "multi")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := otherContainer.Verify(context.Background(), raw); err == nil {
		t.Fatal("expected cross-container token replay to fail")
	}

	ctrlTok, err := signer.MintControl("ctr_shared_1", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifier.VerifyControl(ctrlTok); err != nil {
		t.Fatalf("VerifyControl: %v", err)
	}
	if _, _, _, err := verifier.Verify(context.Background(), ctrlTok); err == nil {
		t.Fatal("control token must not authorize workspace execution")
	}
}
