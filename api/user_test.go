package api

import (
	"path/filepath"
	"testing"

	"google.golang.org/protobuf/proto"

	pb "github.com/packetflinger/q2admind/proto"
)

// Users written to disk read back the same.
func TestUserRoundTrip(t *testing.T) {
	users := []*pb.User{
		{Name: "user1", Email: "user1@example.net"},
		{Name: "user2", Email: "user2@example.net"},
		{Name: "user3", Email: "user3@example.net"},
	}
	file := filepath.Join(t.TempDir(), "users.pb")
	if err := WriteUsers(users, file); err != nil {
		t.Fatal(err)
	}
	got, err := ReadUsersFromDisk(file)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(users) {
		t.Fatalf("read %d users, want %d", len(got), len(users))
	}
	for i := range users {
		if !proto.Equal(got[i], users[i]) {
			t.Errorf("user %d read back as %v, want %v", i, got[i], users[i])
		}
	}
	if _, err := ReadUsersFromDisk(filepath.Join(t.TempDir(), "missing.pb")); err == nil {
		t.Error("reading a missing file gave no error")
	}
}
