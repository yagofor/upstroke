package main

import (
	"image"
	"os"
	"path/filepath"

	"github.com/tc-hib/winres"
	"github.com/tc-hib/winres/version"

	"github.com/yagofor/upstroke/internal/brand"
	"github.com/yagofor/upstroke/internal/window"
)

func resources(dir, v string) error {
	var icons []image.Image
	for _, n := range []int{16, 20, 24, 32, 40, 48, 64, 128, 256} {
		icons = append(icons, window.Icon(n))
	}
	icon, err := winres.NewIconFromImages(icons)
	if err != nil {
		return err
	}
	rs := &winres.ResourceSet{}
	if err := rs.SetIcon(winres.ID(1), icon); err != nil {
		return err
	}
	rs.SetManifest(winres.AppManifest{
		Description: brand.Name, Compatibility: winres.Win10AndAbove, ExecutionLevel: winres.AsInvoker,
		DPIAwareness: winres.DPIPerMonitorV2, LongPathAware: true, UseCommonControlsV6: true,
	})
	info := version.Info{}
	info.SetFileVersion(v)
	info.SetProductVersion(v)
	for key, text := range map[string]string{version.ProductName: brand.Name, version.FileDescription: brand.Name,
		version.CompanyName: brand.Publisher, version.OriginalFilename: brand.ID + ".exe"} {
		if err := info.Set(version.LangDefault, key, text); err != nil {
			return err
		}
	}
	rs.SetVersionInfo(info)
	f, err := os.Create(filepath.Join(dir, "rsrc_windows_amd64.syso"))
	if err != nil {
		return err
	}
	if err := rs.WriteObject(f, winres.ArchAMD64); err != nil {
		return err
	}
	return f.Close()
}
