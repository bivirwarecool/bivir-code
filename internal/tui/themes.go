package tui

// ThemeList holds every built-in color theme, in display order.
var ThemeList = []*Theme{
	{
		ID: "foundry", Name: "Foundry",
		BG: "#0b0f11", Panel: "#0e1315", Panel2: "#141b1e", Panel3: "#1b2428", Panel4: "#233035",
		Text: "#eae8e2", TextSub: "#b8bfbb", Muted: "#808b89", Faint: "#55605f",
		Accent: "#f2b45c", Accent2: "#ffd28c", AccentInk: "#1c1305",
		OK: "#8fd0a0", Warn: "#f2b45c", Danger: "#f0796b", Info: "#83b8d6",
		UserBubble: "#182226", CodeBG: "#080b0d", CodeHead: "#0c1113",
		SynKey: "#e9b26c", SynStr: "#a9c99a", SynNum: "#e0906f", SynCom: "#5c6b6c",
		SynFn: "#8fc0dd", SynType: "#d9c68a", SynOp: "#9aa6a4", SynVar: "#dfe4e0", SynTag: "#d9987a", SynAttr: "#a9c99a",
	},
	{
		ID: "midnight", Name: "Midnight",
		BG: "#070b16", Panel: "#0a1020", Panel2: "#101a30", Panel3: "#17233d", Panel4: "#1f2f50",
		Text: "#e7ecf7", TextSub: "#b3bfd8", Muted: "#7b88a6", Faint: "#4f5b78",
		Accent: "#6d9bff", Accent2: "#9cbcff", AccentInk: "#06122e",
		OK: "#6fd3a4", Warn: "#f0bd6a", Danger: "#f07f8f", Info: "#6d9bff",
		UserBubble: "#131f3a", CodeBG: "#050914", CodeHead: "#091020",
		SynKey: "#8fb0ff", SynStr: "#8fd6b6", SynNum: "#f0a878", SynCom: "#4e5c7c",
		SynFn: "#c3a0ff", SynType: "#7fd0e8", SynOp: "#9fb0d0", SynVar: "#dfe7f7", SynTag: "#f0859a", SynAttr: "#8fd6b6",
	},
	{
		ID: "ember", Name: "Ember",
		BG: "#120d0a", Panel: "#17110d", Panel2: "#1f1712", Panel3: "#2a1f18", Panel4: "#362920",
		Text: "#f2e8df", TextSub: "#c4b3a4", Muted: "#8d7b6d", Faint: "#5e5046",
		Accent: "#ff8a4c", Accent2: "#ffac7d", AccentInk: "#231005",
		OK: "#a3c98f", Warn: "#ffb35c", Danger: "#ff6b6b", Info: "#8fb4d9",
		UserBubble: "#241913", CodeBG: "#0c0806", CodeHead: "#120c09",
		SynKey: "#ff9a66", SynStr: "#b7cf9a", SynNum: "#f2b26a", SynCom: "#6a594e",
		SynFn: "#e8c07a", SynType: "#e0a35c", SynOp: "#b09a8a", SynVar: "#ede1d6", SynTag: "#ff8a6b", SynAttr: "#b7cf9a",
	},
	{
		ID: "plum", Name: "Plum",
		BG: "#0f0b16", Panel: "#140f1d", Panel2: "#1b1427", Panel3: "#251c35", Panel4: "#312545",
		Text: "#ece6f5", TextSub: "#bcb0d0", Muted: "#877b9c", Faint: "#595070",
		Accent: "#c79bf5", Accent2: "#ddbcfb", AccentInk: "#1b0f2b",
		OK: "#8fd6b0", Warn: "#f2bf72", Danger: "#f27b9b", Info: "#8fb8f0",
		UserBubble: "#21182f", CodeBG: "#0a0710", CodeHead: "#100b19",
		SynKey: "#cba6f7", SynStr: "#a6d9b0", SynNum: "#f2b27a", SynCom: "#5d5375",
		SynFn: "#8fc4f0", SynType: "#f0c674", SynOp: "#a99cbd", SynVar: "#e6dff2", SynTag: "#f28ba8", SynAttr: "#a6d9b0",
	},
	{
		ID: "nord", Name: "Nord",
		BG: "#242933", Panel: "#292f3b", Panel2: "#313846", Panel3: "#3b4354", Panel4: "#475166",
		Text: "#e5e9f0", TextSub: "#c0c8d6", Muted: "#8b96ab", Faint: "#5f6b80",
		Accent: "#88c0d0", Accent2: "#a8d4e0", AccentInk: "#12232b",
		OK: "#a3be8c", Warn: "#ebcb8b", Danger: "#d07880", Info: "#81a1c1",
		UserBubble: "#363e4d", CodeBG: "#20252e", CodeHead: "#262c37",
		SynKey: "#81a1c1", SynStr: "#a3be8c", SynNum: "#b48ead", SynCom: "#69758d",
		SynFn: "#88c0d0", SynType: "#8fbcbb", SynOp: "#d8dee9", SynVar: "#e5e9f0", SynTag: "#bf616a", SynAttr: "#a3be8c",
	},
	{
		ID: "gruvbox", Name: "Gruvbox",
		BG: "#1d2021", Panel: "#232627", Panel2: "#2b2b2a", Panel3: "#353332", Panel4: "#42403c",
		Text: "#ebdbb2", TextSub: "#c9b99a", Muted: "#968878", Faint: "#665c54",
		Accent: "#fabd2f", Accent2: "#ffd166", AccentInk: "#282828",
		OK: "#b8bb26", Warn: "#fabd2f", Danger: "#fb4934", Info: "#83a598",
		UserBubble: "#32302f", CodeBG: "#1a1c1c", CodeHead: "#202222",
		SynKey: "#fb6a55", SynStr: "#b8bb26", SynNum: "#d3869b", SynCom: "#75695f",
		SynFn: "#8ec07c", SynType: "#fabd2f", SynOp: "#ebdbb2", SynVar: "#ebdbb2", SynTag: "#fe8019", SynAttr: "#b8bb26",
	},
	{
		ID: "terminal", Name: "Terminal",
		BG: "#050706", Panel: "#080b09", Panel2: "#0d120f", Panel3: "#131a16", Panel4: "#1b2620",
		Text: "#d7f5e1", TextSub: "#9fd0b0", Muted: "#6b947c", Faint: "#3f5c4b",
		Accent: "#4ef08a", Accent2: "#86ffb2", AccentInk: "#032110",
		OK: "#4ef08a", Warn: "#e8e46a", Danger: "#ff6b6b", Info: "#6ad9e8",
		UserBubble: "#0f1b14", CodeBG: "#030504", CodeHead: "#070b08",
		SynKey: "#4ef08a", SynStr: "#b8e986", SynNum: "#e8e46a", SynCom: "#3f5c4b",
		SynFn: "#6ad9e8", SynType: "#86ffb2", SynOp: "#9fd0b0", SynVar: "#d7f5e1", SynTag: "#e8e46a", SynAttr: "#b8e986",
	},
	{
		ID: "pine", Name: "Pine", Light: true,
		BG: "#f4f4f0", Panel: "#eaeae4", Panel2: "#ffffff", Panel3: "#e7e7e0", Panel4: "#dcdcd4",
		Text: "#161b1a", TextSub: "#3c4745", Muted: "#69746f", Faint: "#98a19e",
		Accent: "#0f766e", Accent2: "#12897f", AccentInk: "#ffffff",
		OK: "#1b8a5a", Warn: "#a86500", Danger: "#c93b3b", Info: "#1f6fb2",
		UserBubble: "#e1ebe7", CodeBG: "#fbfbf9", CodeHead: "#f1f1ec",
		SynKey: "#0f766e", SynStr: "#3f7a2e", SynNum: "#a3520f", SynCom: "#8a9491",
		SynFn: "#1f5fa8", SynType: "#7a4bb0", SynOp: "#3d4745", SynVar: "#161b1a", SynTag: "#b03a48", SynAttr: "#3f7a2e",
	},
	{
		ID: "daylight", Name: "Daylight", Light: true,
		BG: "#fbfbfc", Panel: "#f1f3f6", Panel2: "#ffffff", Panel3: "#eceef1", Panel4: "#e2e5ea",
		Text: "#0f172a", TextSub: "#334155", Muted: "#64748b", Faint: "#94a3b8",
		Accent: "#2f5fe0", Accent2: "#4a76f0", AccentInk: "#ffffff",
		OK: "#15803d", Warn: "#b45309", Danger: "#dc2626", Info: "#1d4ed8",
		UserBubble: "#e6edfc", CodeBG: "#f8fafc", CodeHead: "#f1f5f9",
		SynKey: "#1d4ed8", SynStr: "#15803d", SynNum: "#b45309", SynCom: "#94a3b8",
		SynFn: "#7c3aed", SynType: "#0e7490", SynOp: "#475569", SynVar: "#0f172a", SynTag: "#be123c", SynAttr: "#15803d",
	},
	{
		ID: "mist", Name: "Mist", Light: true,
		BG: "#eef0f4", Panel: "#e5e8ee", Panel2: "#ffffff", Panel3: "#e2e6ee", Panel4: "#d6dbe6",
		Text: "#181c2b", TextSub: "#444b61", Muted: "#6d7489", Faint: "#9aa1b4",
		Accent: "#6d4bd8", Accent2: "#8565e6", AccentInk: "#ffffff",
		OK: "#1b875a", Warn: "#a8620a", Danger: "#c43a4a", Info: "#2b66c9",
		UserBubble: "#e6e2f8", CodeBG: "#fbfbfe", CodeHead: "#f0f0f7",
		SynKey: "#6d4bd8", SynStr: "#2b7a4e", SynNum: "#a8620a", SynCom: "#8b92a8",
		SynFn: "#2b66c9", SynType: "#9b3d8a", SynOp: "#444b61", SynVar: "#181c2b", SynTag: "#c43a4a", SynAttr: "#2b7a4e",
	},
}

func init() {
	for _, t := range ThemeList {
		t.finalize()
	}
}

// ThemeByID returns the theme with the given id, falling back to the first.
func ThemeByID(id string) *Theme {
	for _, t := range ThemeList {
		if t.ID == id {
			return t
		}
	}
	return ThemeList[0]
}

// ThemeIndex returns the index of a theme id, or 0.
func ThemeIndex(id string) int {
	for i, t := range ThemeList {
		if t.ID == id {
			return i
		}
	}
	return 0
}
