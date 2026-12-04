package searchcrawler

// SupportsBlogID reports whether the existing verified detail path can serve
// this identity. It grants no crawler or content access.
func SupportsBlogID(id string) bool {
	return detailPath.MatchString("/api/v2/blog/"+id) && !reserved[id]
}
