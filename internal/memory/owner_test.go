package memory

import "github.com/MiragePiyo/lunaria/internal/schedule"

const testOwnerID = "100000000000000001"

func init() {
	schedule.OwnerID = testOwnerID
	schedule.MorningPlaces = []string{"東京"}
}
