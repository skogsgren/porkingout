// Package readonly holds shared read-only rules
package readonly

var ReadOnlyTools = []string{
	"read", "grep", "find", "ls",
	"web_enable", "web_search", "source_check", "fetch_content", "get_search_content",
}

var readOnlyToolSet = func() map[string]bool {
	set := make(map[string]bool, len(ReadOnlyTools))
	for _, name := range ReadOnlyTools {
		set[name] = true
	}
	return set
}()

func IsReadOnlyTool(name string) bool {
	return readOnlyToolSet[name]
}
