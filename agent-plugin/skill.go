package agentplugin

import "embed"

const Folder = "agent-plugin"

const SkillName = "working-with-proctor"

const SkillFolder = "skills/" + SkillName

//go:embed skills/working-with-proctor
var Files embed.FS
