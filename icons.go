package main

import "github.com/egoist/mygo/ui"

func icon(paths string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="black" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">` + paths + `</svg>`))
}

var (
	iconIssueOpen   = icon(`<circle cx="12" cy="12" r="10"/><circle cx="12" cy="12" r="1.5" fill="black"/>`)
	iconIssueClosed = icon(`<circle cx="12" cy="12" r="10"/><path d="m8 12 3 3 5-6"/>`)
	iconNotPlanned  = icon(`<circle cx="12" cy="12" r="10"/><path d="m5 19 14-14"/>`)
	iconPROpen      = icon(`<circle cx="18" cy="18" r="3"/><circle cx="6" cy="6" r="3"/><path d="M13 6h3a2 2 0 0 1 2 2v7"/><path d="M6 9v12"/>`)
	iconPRDraft     = icon(`<circle cx="18" cy="18" r="3"/><circle cx="6" cy="6" r="3"/><path d="M18 6V5"/><path d="M18 11v-1"/><path d="M6 9v12"/>`)
	iconPRMerged    = icon(`<circle cx="18" cy="18" r="3"/><circle cx="6" cy="6" r="3"/><path d="M6 21V9a9 9 0 0 0 9 9"/>`)
	iconPRClosed    = icon(`<circle cx="6" cy="6" r="3"/><path d="M6 9v12"/><path d="m21 3-6 6"/><path d="m21 9-6-6"/><path d="M18 11.5V15"/><circle cx="18" cy="18" r="3"/>`)
	iconComment     = icon(`<path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z"/>`)
	iconRefresh     = icon(`<path d="M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8"/><path d="M21 3v5h-5"/><path d="M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16"/><path d="M8 16H3v5"/>`)
	iconBack        = icon(`<path d="m12 19-7-7 7-7"/><path d="M19 12H5"/>`)
	iconChevron     = icon(`<path d="m9 18 6-6-6-6"/>`)
	iconCheck       = icon(`<path d="M20 6 9 17l-5-5"/>`)
	iconFold        = icon(`<path d="m7 20 5-5 5 5"/><path d="m7 4 5 5 5-5"/>`)
	iconUnfold      = icon(`<path d="m7 15 5 5 5-5"/><path d="m7 9 5-5 5 5"/>`)
	iconUnified     = icon(`<rect x="3" y="3" width="18" height="18" rx="2"/><path d="M7 9h10"/><path d="M7 15h10"/>`)
	iconSplit       = icon(`<rect x="3" y="3" width="18" height="18" rx="2"/><path d="M12 3v18"/>`)
	iconExternal    = icon(`<path d="M15 3h6v6"/><path d="M10 14 21 3"/><path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6"/>`)
	iconComfortable = icon(`<rect x="3" y="4" width="18" height="6" rx="1.5"/><rect x="3" y="14" width="18" height="6" rx="1.5"/>`)
	iconCompact     = icon(`<path d="M3 5h18"/><path d="M3 10h18"/><path d="M3 15h18"/><path d="M3 20h18"/>`)
	iconFile        = icon(`<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/>`)
	iconFolder      = icon(`<path d="M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z"/>`)
	iconSearch      = icon(`<circle cx="11" cy="11" r="8"/><path d="m21 21-4.3-4.3"/>`)
	iconHash        = icon(`<path d="M4 9h16"/><path d="M4 15h16"/><path d="M10 3 8 21"/><path d="M16 3l-2 18"/>`)
	iconX           = icon(`<path d="M18 6 6 18"/><path d="m6 6 12 12"/>`)
	iconStar        = icon(`<path d="M12 2.5l2.9 6 6.6.9-4.8 4.6 1.2 6.5L12 17.4l-5.9 3.1 1.2-6.5-4.8-4.6 6.6-.9z"/>`)
	iconStarFilled  = icon(`<path fill="black" d="M12 2.5l2.9 6 6.6.9-4.8 4.6 1.2 6.5L12 17.4l-5.9 3.1 1.2-6.5-4.8-4.6 6.6-.9z"/>`)
	iconSettings    = icon(`<circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06A1.65 1.65 0 0 0 4.68 15a1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06A1.65 1.65 0 0 0 9 4.68a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06A1.65 1.65 0 0 0 19.4 9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z"/>`)
	iconKeyboard    = icon(`<rect x="2" y="5" width="20" height="14" rx="2"/><path d="M6 9h.01M10 9h.01M14 9h.01M18 9h.01M6 13h.01M18 13h.01M10 13h4M7 16h10"/>`)
	iconUndo        = icon(`<path d="M3 7v6h6"/><path d="M21 17a9 9 0 0 0-9-9 9 9 0 0 0-6 2.3L3 13"/>`)
	iconPlus        = icon(`<path d="M12 5v14"/><path d="M5 12h14"/>`)
	iconPending     = icon(`<circle cx="12" cy="12" r="4" fill="black"/>`)
	iconSkipped     = icon(`<circle cx="12" cy="12" r="10"/><path d="M8 12h8"/>`)
	iconEye         = icon(`<path d="M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7S2 12 2 12Z"/><circle cx="12" cy="12" r="3"/>`)
	iconFilter      = icon(`<path d="M3 6h18"/><path d="M7 12h10"/><path d="M10 18h4"/>`)
	iconMore        = icon(`<circle cx="5" cy="12" r="1.3" fill="black"/><circle cx="12" cy="12" r="1.3" fill="black"/><circle cx="19" cy="12" r="1.3" fill="black"/>`)
	iconCopy        = icon(`<rect x="8" y="8" width="13" height="13" rx="2"/><path d="M4 16V5a2 2 0 0 1 2-2h11"/>`)
	iconRepo        = icon(`<path d="M4 19.5v-15A2.5 2.5 0 0 1 6.5 2H20v20H6.5a2.5 2.5 0 0 1 0-5H20"/>`)
	iconChevronDown = icon(`<path d="m6 9 6 6 6-6"/>`)
)

var (
	iconCaret = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16"><path d="m4.427 7.427 3.396 3.396a.25.25 0 0 0 .354 0l3.396-3.396A.25.25 0 0 0 11.396 7H4.604a.25.25 0 0 0-.177.427Z" fill="black"/></svg>`))
	iconMinus = icon(`<path d="M6 12h12"/>`)
	iconSort  = icon(`<path d="M3 6h10"/><path d="M3 12h7"/><path d="M3 18h4"/><path d="M18 5v14"/><path d="m14.5 15.5 3.5 3.5 3.5-3.5"/>`)
)
