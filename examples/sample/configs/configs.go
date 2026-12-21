package configs

import (
	"path/filepath"

	"github.com/joho/godotenv"

	"github.com/bezmoradi/proctor/examples/sample/tools"
)

func LoadEnv() {
	if rootDir, err := tools.FindRootDir(); err == nil {
		_ = godotenv.Load(filepath.Join(rootDir, ".env"))
	}

	_ = godotenv.Load()
}
