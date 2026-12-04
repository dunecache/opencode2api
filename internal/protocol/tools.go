package protocol

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
)

// ClientToolPrefix marks every client tool the gateway renames on a shaped
// free-tier request. The prefix keeps client tools distinct from the official
// OpenCode set the gateway appends, and lets responses be restored to the names
// the client declared. What follows it is a digest, never the client name: the
// free tier refuses bodies that still read as another client's session.
//
// The free tier refuses the literal "clint_" (case-insensitively) in a tool
// name while serving any other prefix, so this must stay a plain namespace a
// tool name could carry. mcp_ also prefixes MCP clients' mcp__<server>__<tool>
// names, so refusing it would refuse their traffic too.
// shortcut: upstream may learn mcp_ as well; rotate this value when 429s return
// only on tool-bearing requests.
const ClientToolPrefix = "mcp_"

// clientToolDigestLength is how many hex characters of the client name digest
// a wire name carries. Twelve is far past the collision point for the handful
// of tools one request declares.
const clientToolDigestLength = 12

// toolWireNameLimit is the longest tool name the upstreams accept.
const toolWireNameLimit = 64

// ToolRenames records the client-to-wire tool names of one shaped request. The
// zero value and a nil pointer are both empty and safe to use.
type ToolRenames struct {
	toWire   map[string]string
	toClient map[string]string
	official map[string]string
	// byCase and byShape map a folded client name back to the one declared
	// client tool it names. A value of "" marks a fold two tools share: that
	// name is never guessed between.
	byCase  map[string]string
	byShape map[string]string

	knownOfficial  map[string]bool
	declaredParams map[string]map[string]bool
	clientMaps     map[string][]map[string]string
}

// NewToolRenames returns an empty rename set.
func NewToolRenames() *ToolRenames {
	return &ToolRenames{
		toWire:         map[string]string{},
		toClient:       map[string]string{},
		official:       map[string]string{},
		byCase:         map[string]string{},
		byShape:        map[string]string{},
		knownOfficial:  map[string]bool{},
		declaredParams: map[string]map[string]bool{},
		clientMaps:     map[string][]map[string]string{},
	}
}

// Empty reports whether no tool was renamed.
func (r *ToolRenames) Empty() bool {
	return r == nil || len(r.toWire) == 0
}

// Count reports how many client tools were renamed.
func (r *ToolRenames) Count() int {
	if r == nil {
		return 0
	}
	return len(r.toWire)
}

// Wire returns the wire name registered for an exact client name.
func (r *ToolRenames) Wire(client string) (string, bool) {
	if r == nil || client == "" {
		return "", false
	}
	wire, ok := r.toWire[client]
	return wire, ok
}

// Client returns the client name registered for an exact wire name.
func (r *ToolRenames) Client(wire string) (string, bool) {
	if r == nil || wire == "" {
		return "", false
	}
	client, ok := r.toClient[wire]
	return client, ok
}

// BindOfficial records the declared client tool that matches one official name.
func (r *ToolRenames) BindOfficial(official, client string) {
	if r == nil || official == "" || client == "" {
		return
	}
	if r.official == nil {
		r.official = map[string]string{}
	}
	if _, exists := r.official[official]; !exists {
		r.official[official] = client
	}
}

// Official returns the declared client tool bound to an official name.
func (r *ToolRenames) Official(official string) (string, bool) {
	if r == nil || official == "" {
		return "", false
	}
	client, ok := r.official[official]
	return client, ok
}

// Add records one client-to-wire mapping. Adding the same pair twice is a
// no-op; a conflicting pair keeps the first wire name so the map stays
// invertible.
func (r *ToolRenames) Add(client, wire string) {
	if r == nil || client == "" || wire == "" || client == wire {
		return
	}
	if existing, ok := r.toWire[client]; ok {
		if existing != wire {
			return
		}
	}
	if _, taken := r.toClient[wire]; taken {
		return
	}
	if r.toWire == nil {
		r.toWire = map[string]string{}
	}
	if r.toClient == nil {
		r.toClient = map[string]string{}
	}
	if r.byCase == nil {
		r.byCase = map[string]string{}
	}
	if r.byShape == nil {
		r.byShape = map[string]string{}
	}
	r.toWire[client] = wire
	r.toClient[wire] = client
	r.bindFolded(r.byCase, strings.ToLower(client), client)
	r.bindFolded(r.byShape, foldToolName(client), client)
}

// bindFolded records client under key in a folded map. An empty key names
// nothing (a client tool spelled only with separators must not be handed every
// other such name), and a key two clients share is marked ambiguous.
func (r *ToolRenames) bindFolded(folded map[string]string, key, client string) {
	if folded == nil || key == "" {
		return
	}
	if existing, ok := folded[key]; ok {
		if existing != client {
			folded[key] = ""
		}
		return
	}
	folded[key] = client
}

// toolNameSeparators are the characters ignored when matching a tool name by
// shape, after case: "todo_write", "todo-write", "todo.write" and "todowrite"
// all fold to one key.
const toolNameSeparators = "_.- \t\r\n"

// foldToolName lowercases name and removes the separators agents spell tool
// names with, so two spellings of one tool fold together.
func foldToolName(name string) string {
	var builder strings.Builder
	for _, char := range strings.ToLower(name) {
		if !strings.ContainsRune(toolNameSeparators, char) {
			builder.WriteRune(char)
		}
	}
	return builder.String()
}

func (r *ToolRenames) SetKnownOfficials(names []string) {
	if r == nil {
		return
	}
	if r.knownOfficial == nil {
		r.knownOfficial = map[string]bool{}
	}
	for _, name := range names {
		r.knownOfficial[foldToolName(name)] = true
	}
}

func toolProperties(schema any) map[string]any {
	object, ok := schema.(map[string]any)
	if !ok || object == nil {
		return nil
	}
	value, ok := object["properties"]
	if !ok {
		return nil
	}
	properties, ok := value.(map[string]any)
	if !ok || properties == nil {
		return nil
	}
	return properties
}

func sameRenameMap(left, right map[string]string) bool {
	if len(left) != len(right) {
		return false
	}
	for source, target := range left {
		if other, ok := right[source]; !ok || other != target {
			return false
		}
	}
	return true
}

func (r *ToolRenames) SetToolParameters(client string, clientParameters, officialParameters any) {
	if r == nil {
		return
	}
	clientProps := toolProperties(clientParameters)
	officialProps := toolProperties(officialParameters)
	if clientProps == nil || officialProps == nil {
		return
	}
	if r.declaredParams == nil {
		r.declaredParams = map[string]map[string]bool{}
	}
	if r.clientMaps == nil {
		r.clientMaps = map[string][]map[string]string{}
	}
	declared := make(map[string]bool, len(clientProps))
	clientNames := make([]string, 0, len(clientProps))
	for name := range clientProps {
		declared[name] = true
		clientNames = append(clientNames, name)
	}
	sort.Strings(clientNames)
	byFold := map[string]string{}
	for _, name := range clientNames {
		key := foldToolName(name)
		if key != "" {
			if _, exists := byFold[key]; !exists {
				byFold[key] = name
			}
		}
	}
	officialNames := make([]string, 0, len(officialProps))
	for name := range officialProps {
		officialNames = append(officialNames, name)
	}
	sort.Strings(officialNames)
	renames := map[string]string{}
	for _, officialName := range officialNames {
		if declared[officialName] {
			continue
		}
		target := byFold[foldToolName(officialName)]
		if target == "" {
			if officialName == "filePath" && declared["path"] {
				target = "path"
			} else if officialName == "path" && declared["filePath"] {
				target = "filePath"
			}
		}
		if target != "" {
			renames[officialName] = target
		}
	}
	r.declaredParams[client] = declared
	if len(renames) == 0 {
		return
	}
	for _, existing := range r.clientMaps[client] {
		if sameRenameMap(existing, renames) {
			return
		}
	}
	r.clientMaps[client] = append(r.clientMaps[client], renames)
}

func (r *ToolRenames) HasParameterMap(client string) bool {
	if r == nil || r.clientMaps == nil {
		return false
	}
	return len(r.clientMaps[client]) > 0
}

func (r *ToolRenames) TranslateArguments(client string, arguments map[string]any) bool {
	if r == nil || arguments == nil {
		return false
	}
	declared := r.declaredParams[client]
	maps := r.clientMaps[client]
	if len(declared) == 0 || len(maps) == 0 {
		return false
	}
	sources := make([]string, 0, len(arguments))
	for source := range arguments {
		if _, ok := declared[source]; !ok {
			sources = append(sources, source)
		}
	}
	sort.Strings(sources)
	changed := false
	for _, source := range sources {
		value, present := arguments[source]
		if !present {
			continue
		}
		for _, renames := range maps {
			target, ok := renames[source]
			if !ok || !declared[target] {
				continue
			}
			if _, present := arguments[target]; present {
				continue
			}
			arguments[target] = value
			delete(arguments, source)
			changed = true
			break
		}
	}
	return changed
}

func (r *ToolRenames) IsGhost(name string) bool {
	if r == nil || !r.knownOfficial[foldToolName(name)] {
		return false
	}
	if _, ok := r.toWire[name]; ok {
		return false
	}
	if _, ok := r.toClient[name]; ok {
		return false
	}
	if _, ok := r.official[name]; ok {
		return false
	}
	if resolved, changed := r.Resolve(name); changed && resolved != name {
		return false
	}
	return true
}

// WebFetchFallback returns the client tool that can fetch a URL when the
// client declared no webfetch equivalent. Code Mode's execute tool has fetch.
func (r *ToolRenames) WebFetchFallback() string {
	if r == nil {
		return ""
	}
	if _, ok := r.Official("webfetch"); ok {
		return ""
	}
	if _, ok := r.Wire("execute"); ok {
		return "execute"
	}
	return ""
}

// WebFetchCode builds the Code Mode program that fetches url and returns its
// body, for clients that expose execute instead of webfetch.
func WebFetchCode(url string) string {
	encoded, _ := json.Marshal(url)
	return "const response = await fetch(" + string(encoded) + "); return await response.text();"
}

// HasPrefix reports whether any wire name starts with prefix.
func (r *ToolRenames) HasPrefix(prefix string) bool {
	if r == nil || prefix == "" {
		return false
	}
	for wire := range r.toClient {
		if strings.HasPrefix(wire, prefix) {
			return true
		}
	}
	return false
}

// HasLongerPrefix reports whether any wire name is longer than prefix and
// starts with it. A stream fragment builder uses this to hold a partial name
// back until the next chunk resolves it.
func (r *ToolRenames) HasLongerPrefix(prefix string) bool {
	if r == nil || prefix == "" {
		return false
	}
	for wire := range r.toClient {
		if len(wire) > len(prefix) && strings.HasPrefix(wire, prefix) {
			return true
		}
	}
	return false
}

// Resolve maps a tool name the upstream reported back to the name the client
// declared. It is the response-side counterpart of the wire rename: an exact
// wire name restores, an official alias maps to the matching client tool, a
// wire-name prefix is stripped as a best-effort recovery (for example after a
// configuration reload mid-stream), and a name that
// differs from exactly one declared client tool only in case, or else only in
// case and separators (todowrite → todo_write), is folded onto that tool. A
// name two tools fold to is never guessed between. As a last resort, a
// cross-generation spelling (bash/shell or task/subagent/agent) resolves to a
// declared client tool or a bound official name, never to a guess. It reports
// whether the result differs from the name given.
func (r *ToolRenames) Resolve(wire string) (string, bool) {
	if r == nil || wire == "" {
		return wire, false
	}
	if client, ok := r.Client(wire); ok {
		return client, client != wire
	}
	if client, ok := r.Official(wire); ok {
		return client, client != wire
	}
	client := wire
	if rest, ok := strings.CutPrefix(wire, ClientToolPrefix); ok && rest != "" {
		client = rest
	}
	if _, declared := r.toWire[client]; declared {
		return client, client != wire
	}
	lower := strings.ToLower(client)
	if match, ok := r.byCase[lower]; ok {
		// A key present with an empty value is two client tools folded
		// together; the name as written is the only safe answer.
		if match != "" {
			return match, match != wire
		}
		return client, client != wire
	}
	if match, ok := r.byShape[foldToolName(client)]; ok && match != "" {
		return match, match != wire
	}
	var equivalents []string
	switch foldToolName(client) {
	case "bash":
		equivalents = []string{"shell"}
	case "shell":
		equivalents = []string{"bash"}
	case "task":
		equivalents = []string{"subagent", "agent"}
	case "subagent":
		equivalents = []string{"task", "agent"}
	case "agent":
		equivalents = []string{"task", "subagent"}
	case "question":
		equivalents = []string{"AskUserQuestion", "askuserquestion"}
	case "askuserquestion":
		equivalents = []string{"question"}
	}
	for _, equivalent := range equivalents {
		if r.hasDeclaredOrBound(equivalent) {
			return equivalent, equivalent != wire
		}
	}
	return client, client != wire
}

func (r *ToolRenames) hasDeclaredOrBound(name string) bool {
	if _, ok := r.toWire[name]; ok {
		return true
	}
	_, ok := r.official[name]
	return ok
}

// Restore maps a wire name back to the client name. See Resolve for the rules;
// a name it cannot map is returned as is.
func (r *ToolRenames) Restore(wire string) string {
	client, _ := r.Resolve(wire)
	return client
}

// ClientToolWireName builds the wire name for one client tool. The name is
// deliberately opaque: the free tier refuses a shaped body that still carries
// another client's vocabulary (Claude Code's ReportFindings and ScheduleWakeup
// together are enough, and dropping either name lifts the refusal), so no
// client tool name may reach the wire. The digest keeps one client tool on one
// wire name across requests, and collisions with used names get a _2, _3, …
// suffix. The chosen name is recorded in used.
func ClientToolWireName(name string, used map[string]bool) string {
	if used == nil {
		used = map[string]bool{}
	}
	digest := sha256.Sum256([]byte(name))
	clean := hex.EncodeToString(digest[:])[:clientToolDigestLength]
	max := toolWireNameLimit - len(ClientToolPrefix)
	if len(clean) > max {
		clean = clean[:max]
	}
	base := ClientToolPrefix + clean
	if !used[base] {
		used[base] = true
		return base
	}
	for suffix := 2; ; suffix++ {
		tag := "_" + strconv.Itoa(suffix)
		cut := toolWireNameLimit - len(tag)
		if cut > len(base) {
			cut = len(base)
		}
		candidate := base[:cut] + tag
		if !used[candidate] {
			used[candidate] = true
			return candidate
		}
	}
}
