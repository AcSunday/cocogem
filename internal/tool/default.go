// Package tool assembles the default self-contained host tool registry from
// its domain subpackages (fs, exec, web, preview).
package tool

import (
	"sync"

	toolexec "github.com/AcSunday/cocogem/internal/tool/exec"
	toolfs "github.com/AcSunday/cocogem/internal/tool/fs"
	"github.com/AcSunday/cocogem/internal/tool/preview"
	"github.com/AcSunday/cocogem/internal/tool/registry"
	"github.com/AcSunday/cocogem/internal/tool/web"
)

// NewDefaultRegistry returns a fresh Registry populated with all host ToolSpecs.
func NewDefaultRegistry() *registry.Registry {
	reg := registry.New()
	toolfs.Register(reg)
	toolexec.Register(reg)
	web.Register(reg)
	preview.Register(reg)
	return reg
}

var (
	defaultOnce sync.Once
	defaultReg  *registry.Registry
)

// Default returns the shared immutable host tool registry.
func Default() *registry.Registry {
	defaultOnce.Do(func() {
		defaultReg = NewDefaultRegistry()
	})
	return defaultReg
}
