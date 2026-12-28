package analytics

// ReadScope keeps discussions out of historical read_blog and read_duration
// queries, including when a public ID happens to exist in both collections.
type ReadScope struct {
	Name, Open, Duration, Prefix string
}

var Article = ReadScope{"article", "read_blog", "read_duration", "r1-"}
var Discussion = ReadScope{"discussion", "read_discussion", "discussion_duration", "d1-"}

func (s ReadScope) IsRead(action string) bool {
	return action == s.Open || action == s.Duration
}
func (s ReadScope) ID() string { return s.Name + "_id" }
