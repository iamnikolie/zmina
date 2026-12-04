package ui

import (
	"encoding/json"
	"os"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type labelledRow struct {
	Words  string   `json:"words"`
	Labels []string `json:"labels"`
}

// TestSameQuestionFromTwoNodesReadsApart renders static/app.js's question rows under Node with a fake DOM
// (testdata/app-labels.js): in All the same question from two nodes carries each node's label, on the cockpit and on
// the lean page; a view filtered to that node or crew drops what the switch already says.
func TestSameQuestionFromTwoNodesReadsApart(t *testing.T) {
	node := requireNode(t, "node is not installed: the page's rows are not rendered")

	raw, err := exec.Command(node, "testdata/app-labels.js", "static/app.js").Output()
	require.NoError(t, err)

	var views map[string]map[string][]labelledRow
	require.NoError(t, json.Unmarshal(raw, &views))

	for _, layout := range []string{"cockpit", "lean"} {
		all := views["all"][layout]
		require.Len(t, all, 2, layout)
		assert.Equal(t, []string{"node-a"}, all[0].Labels, layout)
		assert.Equal(t, []string{"node-b"}, all[1].Labels, layout)
		assert.NotEqual(t, all[0].Words, all[1].Words, layout+": the two rows read apart")

		for _, f := range []string{"node:node-b", "node-b/default"} {
			assert.Empty(t, views[f][layout][1].Labels, layout+" "+f+": the switch already names it")
		}
	}
}

// TestPhoneTabs runs static/app.js's phone tabs (D-09, D-12) under Node: Talk opens the scoped crew's dispatcher once
// the scope changed, Back to the entry the page opened on without a hash returns to the tab it opened on, Agents draws one row per role in its groups, and a by-hand item opens as a sheet.
func TestPhoneTabs(t *testing.T) {
	node := requireNode(t, "node is not installed: the page's tabs are not run")

	raw, err := exec.Command(node, "testdata/app-labels.js", "static/app.js", "phone").Output()
	require.NoError(t, err)

	var res struct {
		SameScope  struct{ Crew, Role string } `json:"sameScope"`
		OtherScope struct{ Crew, Role string } `json:"otherScope"`
		Back       struct{ Tab, Body string }  `json:"back"`
		KbPhone    string                      `json:"keyboardPhone"`
		KbDesktop  string                      `json:"keyboardDesktop"`
		Agents     []struct {
			Cls, Text string
			Rows      []struct{ Cls, Text string }
		} `json:"agents"`
		Readout []string          `json:"readout"`
		Anchors map[string]string `json:"anchors"`
		BothRed string            `json:"bothRed"`
		Merged  struct {
			Head string   `json:"head"`
			Rows []string `json:"rows"`
		} `json:"merged"`
		Hand  []string `json:"hand"`
		Head  string   `json:"head"`
		Sheet []string `json:"sheet"`
	}
	require.NoError(t, json.Unmarshal(raw, &res))

	assert.Equal(t, "default/dev", res.SameScope.Crew+"/"+res.SameScope.Role, "the scope it was opened under keeps the conversation")
	assert.Equal(t, "node-b/ops/dispatcher", res.OtherScope.Crew+"/"+res.OtherScope.Role, "another scope talks to its own dispatcher")
	assert.Equal(t, "agents", res.Back.Tab)
	assert.Equal(t, "agents", res.Back.Body)
	assert.Contains(t, res.KbPhone, "keyboard", "a field in the conversation hides the bar on the phone")
	assert.NotContains(t, res.KbDesktop, "keyboard", "never on the desktop")
	assert.NotContains(t, res.KbDesktop, "kb", "nor as the board's own class")

	// D-12 a1, a2 rows in D-19's blocks, one per crew: the readout (a); a crew with a role down first, ties by name; its
	// head says its machines and how its roles stand; inside, down then waiting (a question on screen, then the oldest
	// wait), then working, then the idle ones folded into one line (opened here); a row names no machine while the crew
	// lives on one. A down role that holds nothing, a spare crew and the roles that wait never show twice.
	assert.Equal(t, []string{"5 waiting on you", "2 working", "1 idle"}, res.Readout)
	// One crew has all three here: waiting goes to its block, working to its head, idle to its idle line.
	assert.Equal(t, map[string]string{"ag-wait": "crew:default ags cg", "ag-work": " cg-h", "ag-idle": " cg-idle"}, res.Anchors)
	require.Len(t, res.Agents, 3)
	group := func(i int) []string {
		var out []string
		for _, r := range res.Agents[i].Rows {
			out = append(out, r.Cls+" | "+r.Text)
		}

		return out
	}
	assert.Equal(t, "defaultnode-a1 down · 3 waiting · 2 working · 1 idle", res.Agents[0].Text)
	assert.Equal(t, []string{
		"ag x | devopsDown · holds T-2›",
		"ag n | designerAsks: Which palette?›",
		"ag n | 2reviewerCheck the copy4 d›",
		"ag n | dispatcherShip it?1 h›",
		"ag busy one | tester3 min›",
		"ag busy two | devBuild the login page11 min›",
		"cg-idle | 1 idle · scribe›",
		"ag idle one | scribe40 min›",
	}, group(0))
	assert.Equal(t, "opsnode-b1 down", res.Agents[1].Text)
	assert.Equal(t, []string{"ag x | dispatcherTicker stopped · the crew does not wake›"}, group(1))
	assert.Equal(t, "Yours by hand1 · oldest 8 d ›", res.Agents[2].Text)
	// g1, g2: the same crew on another machine joins its block, and then each row names its machine.
	assert.Equal(t, "defaultnode-a · node-b1 down · 3 waiting · 3 working · 2 idle", res.Merged.Head)
	assert.Equal(t, []string{"devopsnode-aDown · holds T-2›", "designernode-aAsks: Which palette?›", "2reviewernode-aCheck the copy4 d›",
		"dispatchernode-aShip it?1 h›", "buildernode-b2 min›", "testernode-a3 min›", "devnode-aBuild the login page11 min›",
		"2 idle · dispatcher node-b, scribe node-a›", "dispatchernode-b9 min›", "scribenode-a40 min›"}, res.Merged.Rows)
	assert.Equal(t, "Ticker stopped · the crew does not wake · Down · holds T-9", res.BothRed, "a down dispatcher over a stopped ticker says both")

	// l1: Later's by-hand list, and its item as a sheet with one primary and Talk to the role that raised it.
	assert.Equal(t, "Yours by hand", res.Head)
	assert.Equal(t, []string{"Sign in and publishdefault · 8 d›"}, res.Hand)
	assert.Equal(t, []string{"", "Yours by hand · raised by dispatcher · default · 8 d", "Sign in and publish",
		"Sign in and publish the test board", "Done", "Talk to dispatcher"}, res.Sheet)
}

// TestDecidedReadsLikeACheckOnThePage runs static/app.js's question row under Node: a decided item (a role took the
// decision itself) has Done and an answer in words and no No, as a check has, and its opened row says why and what was
// not done; a decision keeps its No.
func TestDecidedReadsLikeACheckOnThePage(t *testing.T) {
	node := requireNode(t, "node is not installed: the page's rows are not rendered")

	raw, err := exec.Command(node, "testdata/app-labels.js", "static/app.js", "decided").Output()
	require.NoError(t, err)

	var res struct {
		Rows map[string]struct {
			Buttons []string `json:"buttons"`
			Panel   []string `json:"panel"`
		} `json:"rows"`
		Acted  []string `json:"acted"`
		Checks []bool   `json:"checks"`
	}
	require.NoError(t, json.Unmarshal(raw, &res))

	assert.Equal(t, []string{"decided done: Reviewed", "check done: Sent to the dispatcher"}, res.Acted,
		"a decided item read is only reviewed; a check is sent")
	assert.Equal(t, []string{"Answer…", "Done", "Later"}, res.Rows["decided"].Buttons)
	assert.Equal(t, res.Rows["check"].Buttons, res.Rows["decided"].Buttons, "as a check")
	assert.Equal(t, []string{"Answer…", "Later", "No"}, res.Rows["decision"].Buttons)
	assert.Equal(t, []string{"links point at it", "Instead of: rename the flag"}, res.Rows["decided"].Panel)
	assert.Equal(t, []bool{true, false}, res.Checks)
}

// TestDecidedItemsAreCountedNowhere draws the whole page of static/app.js under Node: with only decided items the title,
// the favicon and the line of counts say nothing waits, and beside a real ask they are not in its count; they are a group
// of their own, newest first, on the lean page and the cockpit; on the phone they are not among the waiting and not "yours
// by hand", but a list of their own.
func TestDecidedItemsAreCountedNowhere(t *testing.T) {
	node := requireNode(t, "node is not installed: the page is not drawn")

	raw, err := exec.Command(node, "testdata/app-labels.js", "static/app.js", "counts").Output()
	require.NoError(t, err)

	type view struct {
		Title         string   `json:"title"`
		Amber         bool     `json:"amber"`
		Say           string   `json:"say"`
		AskHead       string   `json:"askHead"`
		DecidedHidden bool     `json:"decidedHidden"`
		DecidedHead   string   `json:"decidedHead"`
		DecidedRows   []string `json:"decidedRows"`
		MoveAsks      []string `json:"moveAsks"`
		MoveDecHead   string   `json:"moveDecHead"`
		MoveDec       []string `json:"moveDec"`
		Phone         struct {
			Waiting, Hand, Decided []string
		} `json:"phone"`
	}

	var res map[string]view
	require.NoError(t, json.Unmarshal(raw, &res))

	newestFirst := []string{"default/A-3", "default/A-2"}

	only := res["only"]
	assert.Equal(t, "zmina", only.Title, "no answer to give")
	assert.False(t, only.Amber, "no mark on the favicon")
	assert.Equal(t, "You hold 0 · answer 0 · in progress 0 · parked 0", only.Say)
	assert.Equal(t, "Answer 0", only.AskHead)
	assert.False(t, only.DecidedHidden)
	assert.Equal(t, "Decided, for your review 2", only.DecidedHead)
	assert.Equal(t, newestFirst, only.DecidedRows)
	assert.Empty(t, only.MoveAsks)
	assert.Equal(t, newestFirst, only.MoveDec, "the cockpit has them in a group of their own")
	assert.Equal(t, "Decided, for your review", only.MoveDecHead)
	assert.Empty(t, only.Phone.Waiting)
	assert.Empty(t, only.Phone.Hand)
	assert.Equal(t, []string{"A-3", "A-2"}, only.Phone.Decided)

	mixed := res["mixed"]
	assert.Equal(t, "zmina · answer 2", mixed.Title, "an ask and a check; the decided ones are not counted")
	assert.True(t, mixed.Amber)
	assert.Equal(t, "You hold 0 · answer 2 · in progress 0 · parked 0", mixed.Say)
	assert.Equal(t, newestFirst, mixed.DecidedRows)
	assert.Equal(t, []string{"default/A-9", "default/A-8"}, mixed.MoveAsks, "the decided ones are not among the asks")
	assert.Equal(t, []string{"A-9"}, mixed.Phone.Waiting)
	assert.Equal(t, []string{"A-8"}, mixed.Phone.Hand, "only a check is by hand")
	assert.Equal(t, []string{"A-3", "A-2"}, mixed.Phone.Decided)
}

// requireNode is the node binary; without one the test skips, except in CI, where a skip would read as a pass.
func requireNode(t *testing.T, why string) string {
	t.Helper()

	node, err := exec.LookPath("node")
	if err == nil {
		return node
	}

	if os.Getenv("CI") != "" {
		t.Fatal(why + " (CI must run it)")
	}

	t.Skip(why)

	return ""
}

// TestMapByOrganization draws the cockpit's map under Node: a lane per organization (the one a crew names, else the
// crew's own name), an organization opened as its crews with a column per machine and the page scoped to it, a seat
// read on two machines as one role, and the switch back to the sessions and the board.
func TestMapByOrganization(t *testing.T) {
	node := requireNode(t, "node is not installed: the map is not drawn")

	raw, err := exec.Command(node, "testdata/app-labels.js", "static/app.js", "map").Output()
	require.NoError(t, err)

	var res struct {
		On    bool `json:"on"`
		Lanes []struct {
			K, Want, Org, Work, Others string
			Dots                       []string
		} `json:"lanes"`
		Head  string `json:"head"`
		Crews []struct {
			Head     string
			Machines []string
		} `json:"crews"`
		MoveAsks   []string                    `json:"moveAsks"`
		Dispatcher struct{ Crew, Role string } `json:"dispatcher"`
		GoneFilter string                      `json:"goneFilter"`
		SameName   []string                    `json:"sameName"`
		Running    []string                    `json:"running"`
		BothUp     []string                    `json:"bothUp"`
		Quiet      []string                    `json:"quiet"`
		Oldest     []string                    `json:"oldest"`
		Ring       []string                    `json:"ring"`
		Chain      []string                    `json:"chain"`
		Ticker     []string                    `json:"ticker"`
		Board      bool                        `json:"board"`
	}
	require.NoError(t, json.Unmarshal(raw, &res))

	assert.True(t, res.On, "more than one crew: the map is what the right side shows")
	require.Len(t, res.Lanes, 2, "two crews of one organization are one lane")

	acme := res.Lanes[0]
	assert.Equal(t, "org:acme", acme.K, "the organization with a role down comes first")
	assert.Equal(t, "2seo downholds «Write the page titles»dispatcherShip it?", acme.Want, "the two questions as the readouts count them; the role down on its own line, its task by its title")
	assert.Contains(t, acme.Org, "shop · office")
	assert.Contains(t, acme.Org, "1 down · 2 waiting on you · 1 working · 2 idle")
	assert.Contains(t, acme.Work, "devBuild the login page")
	assert.Equal(t, []string{"node-a:xnbi", "node-b:ni"}, acme.Dots, "a dot per role on its machine, as many as the line above counts; the seat on two machines once, where it runs")
	assert.Equal(t, "alex", acme.Others)

	own := res.Lanes[1]
	assert.Equal(t, "org:default", own.K, "a crew in no organization stands as its own")
	assert.Equal(t, "1writerWhich font?", own.Want)
	assert.Equal(t, "—", own.Others)
	assert.Contains(t, own.Work, "1 waiting on you", "a lane where nobody works says who waits")

	assert.Contains(t, res.Head, "All organizations›acme")
	require.Len(t, res.Crews, 2)
	assert.Contains(t, res.Crews[0].Head, "shop", "the crew with a role down first")
	assert.Contains(t, res.Crews[0].Head, "1 down · 1 waiting on you · 1 working · 2 idle")
	assert.Contains(t, res.Crews[0].Head, "waits on alex")
	require.Len(t, res.Crews[0].Machines, 2)
	assert.Contains(t, res.Crews[0].Machines[0], "node-a: x seodownholds «Write the page titles»")
	assert.Contains(t, res.Crews[0].Machines[0], "b devworking · 5 minBuild the login page")
	assert.Contains(t, res.Crews[0].Machines[1], "node-b: n opswaiting on you · 20 minWhich host?",
		"the copy that runs says how the seat stands; the copy not started only adds what waits on it")
	assert.Contains(t, res.Crews[0].Machines[1], "i dispatcher", "two copies that both run are two roles")
	assert.Equal(t, []string{"office/A-1", "shop/A-4"}, res.MoveAsks, "your move follows the organization")
	assert.Equal(t, "shop/dispatcher", res.Dispatcher.Crew+"/"+res.Dispatcher.Role, "Talk opens a dispatcher of the organization")
	assert.Equal(t, "all", res.GoneFilter, "an organization that is gone falls back to All")
	assert.True(t, res.Board, "the switch puts the sessions and the board back")

	assert.Equal(t, []string{"org:acme | nothing | acme›default1 idle | nobody workingnode-a",
		"org:example | nothing | example›default1 idle | nobody workingnode-b"}, res.SameName,
		"two crews of one name in two organizations are two lanes")
	assert.Equal(t, "org:shop | nothing | shop›1 working | devworkingnode-b", res.Running[0],
		"a copy that is not started never turns a running role into one that is down")
	assert.Contains(t, res.BothUp, "org:shop | nothing | shop›2 idle | nobody workingnode-anode-b")
	assert.Equal(t, []string{"org:lab | nothing | lab› | no role is up", "org:office | nothing | office›1 idle | nobody workingnode-a",
		"org:shop | 1 | shop› | no role is up"}, res.Quiet, "a crew with nobody up stays on the map, with what it wants")
	assert.Equal(t, "org:acme | 2dev-zOLD | acme›a · z2 waiting on you | 2 waiting on younode-a", res.Oldest[0],
		"the oldest wait of the organization leads, whichever crew it is in")

	require.Len(t, res.Ring, 2, "crews retired into each other in a ring do not stop the map")
	assert.Equal(t, "org:a | 1devShip it? | a›1 waiting on you | 1 waiting on younode-a", res.Ring[0])
	assert.Equal(t, "org:other | nothing | other›1 idle | nobody workingnode-a", res.Ring[1])
	assert.Equal(t, []string{"a", "acme"}, res.Chain, "a chain of retired crews ends at the crew it went on as")
	assert.Equal(t, "org:shop | 1dispatcherTicker stopped · the crew does not wake | shop›1 down | nobody workingnode-a", res.Ticker[0],
		"a copy that is not started does not hide that the running copy's crew lost its ticker")
}

// TestNowScreen draws the first screen under Node: the sentence names what runs out first, the cards stand in the
// order of what will wait least (a deadline within two days, a role down that holds work, a question that stops a
// role, a task the owner holds), checks with a deadline stand as one card, only the first card's answer is the
// filled button, a role stopped at a question on its screen is urgent by itself, a date long past is no deadline, a decided item is counted apart, and «Everything» puts it away.
func TestNowScreen(t *testing.T) {
	node := requireNode(t, "node is not installed: the first screen is not drawn")

	raw, err := exec.Command(node, "testdata/app-labels.js", "static/app.js", "now").Output()
	require.NoError(t, err)

	var res struct {
		On    bool   `json:"on"`
		Off   bool   `json:"off"`
		Say   string `json:"say"`
		Sub   string `json:"sub"`
		Cards []struct {
			Title, When, Also string
			Buttons           []string
		} `json:"cards"`
		Orgs   []string `json:"orgs"`
		Links  []string `json:"links"`
		Prompt struct {
			Say, Sub string
			Buttons  []string
			Orgs     []string
			Where    string
		} `json:"prompt"`
		Other     string   `json:"other"`
		Over      string   `json:"over"`
		AfterOver string   `json:"afterOver"`
		SameStale []string `json:"sameStale"`
		SameSent  []string `json:"sameSent"`
		FarStale  []string `json:"farStale"`
		FarSent   []string `json:"farSent"`
	}
	require.NoError(t, json.Unmarshal(raw, &res))

	assert.True(t, res.On, "a wide screen opens on Now")
	assert.Equal(t, "Today 22:50: Sign in on the server", res.Say)
	assert.Equal(t, "2 blocked on you · 2 questions can wait · 1 working", res.Sub)

	require.Len(t, res.Cards, 4)
	assert.Empty(t, res.Cards[0].Title, "the sentence already says the first card's title")
	assert.Equal(t, "Sign in on the laptop | tomorrow 11:47", res.Cards[0].Also, "checks with a deadline are one card")
	assert.Equal(t, []string{"Done*", "Answer differently", "Talk to dispatcher"}, res.Cards[0].Buttons, "the one filled button")
	assert.Equal(t, "ops is down and holds work", res.Cards[1].Title)
	assert.Equal(t, "May dev ask the customer?", res.Cards[2].Title, "a question that stops a role comes before a held task")
	assert.Equal(t, []string{"Yes, ask", "Answer differently", "Talk to dev"}, res.Cards[2].Buttons)
	assert.Equal(t, "Grant the report role", res.Cards[3].Title)

	assert.Equal(t, []string{"acmea role is down · 2 wait on your answer", "defaulta deadline is close", "labquiet"}, res.Orgs)
	assert.Equal(t, []string{"Can wait: 2 ›nobody is stopped by them", "1 decided without you today ›see what you disagree with"}, res.Links)

	// A role stopped at a question on its screen is urgent with nothing on the owner's list.
	assert.Equal(t, "writer asks: Approve this command?", res.Prompt.Say)
	assert.Equal(t, "1 blocked on you · 1 working", res.Prompt.Sub)
	assert.Equal(t, []string{"Yes*", "No", "Talk to writer"}, res.Prompt.Buttons, "the dialog's choices, then Talk")
	assert.Equal(t, []string{"acme1 working", "defaultquiet", "lab1 waits on your answer"}, res.Prompt.Orgs)
	assert.Equal(t, "lab · Bash: make test", res.Prompt.Where, "the asker's own crew")
	assert.Equal(t, "Not sent: peer: boom", res.Other, "another failure is said as it came")
	assert.Equal(t, "writer is no longer asking this: it was answered on its screen or went on. Write to it if you have more to say.", res.Over)
	assert.Equal(t, "Nothing urgent.", res.AfterOver, "a question that is gone from the role's screen leaves Now at once")
	gone, back := "Nothing urgent.", "writer asks: Approve this command?"
	assert.Equal(t, []string{gone, gone, back}, res.SameStale, "held back while a snapshot still carries it, released by one that does not, shown when asked again")
	assert.Equal(t, []string{gone, gone, back}, res.SameSent, "the same after a choice that went through")
	farBack := "clerk asks: Send the letter?"
	assert.Equal(t, []string{gone, gone, farBack}, res.FarStale, "a remote crew's role the same")
	assert.Equal(t, []string{gone, gone, farBack}, res.FarSent)

	assert.True(t, res.Off, "Everything puts the first screen away")
}
