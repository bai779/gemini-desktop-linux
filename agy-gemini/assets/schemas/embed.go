package schemas

import "embed"

// FS embeds all FirstPartyToolSchemas JSON files.
//
//go:embed *.json
var FS embed.FS
