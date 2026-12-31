package main

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"velodesk-server/internal/auth"
	"velodesk-server/internal/database"
)

func TestResetMasterPassword(t *testing.T) {
	ctx := context.Background()
	store := database.NewMemoryStore()
	tenant := &database.Tenant{Name: "Alfa", Slug: "alfa"}
	if err := store.CreateTenant(ctx, tenant); err != nil {
		t.Fatal(err)
	}
	master := &database.User{Name: "M", Email: "master@velodesk.test", PasswordHash: "antiga", Role: database.RoleSuperAdmin}
	manager := &database.User{TenantID: tenant.ID, Name: "G", Email: "gerente@alfa.test", PasswordHash: "antiga", Role: database.RoleCompanyAdmin}
	for _, u := range []*database.User{master, manager} {
		if err := store.CreateUser(ctx, u); err != nil {
			t.Fatal(err)
		}
	}

	for _, email := range []string{"ninguem@velodesk.test", manager.Email, ""} {
		if _, err := resetMasterPassword(ctx, store, email); err == nil {
			t.Errorf("%q: o comando só pode alcançar o master", email)
		}
	}
	if got, _ := store.GetUserByIDGlobal(ctx, manager.ID); got.PasswordHash != "antiga" {
		t.Error("o comando mudou a senha de um gerente")
	}

	password, err := resetMasterPassword(ctx, store, "Master@velodesk.test")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := store.GetUserByIDGlobal(ctx, master.ID)
	if ok, _ := auth.VerifyPassword(password, got.PasswordHash); !ok || got.ProvisionalUntil == nil || got.TokenVersion != 1 || got.TenantID != uuid.Nil {
		t.Errorf("a redefinição não valeu: %+v", got)
	}
}
