package schedule

import "testing"

const testOwnerID = "100000000000000001"

func init() { OwnerID = testOwnerID }

func TestNoOwnerWhenUnset(t *testing.T) {
	OwnerID = ""
	defer func() { OwnerID = testOwnerID }()
	if IsOwner("") || CanManage("someone", "") || Cap("") != MemberCap {
		t.Fatal("empty OwnerID must not grant owner rights")
	}
	if !CanManage("u1", "u1") || CanManage("u1", "u2") {
		t.Fatal("creator check broken")
	}
}

func TestNoMorningDraftWithoutPlaces(t *testing.T) {
	saved := MorningPlaces
	defer func() { MorningPlaces = saved }()
	MorningPlaces = nil
	if _, ok := MorningDraft("c"); ok {
		t.Fatal("no places must not seed the morning rain")
	}
	MorningPlaces = []string{"東京"}
	if _, ok := MorningDraft("c"); !ok {
		t.Fatal("places must seed the morning rain")
	}
}
