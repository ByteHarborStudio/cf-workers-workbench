package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/png"
	"os"

	"github.com/tc-hib/winres"
	"github.com/tc-hib/winres/version"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "Usage: windowsresources <output.syso>")
		os.Exit(2)
	}
	if err := writeResources(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func writeResources(output string) error {
	config, err := os.ReadFile("wails.json")
	if err != nil {
		return err
	}
	var project struct {
		Output string `json:"outputfilename"`
		Info   struct {
			Name    string `json:"productName"`
			Version string `json:"productVersion"`
		} `json:"info"`
	}
	if err := json.Unmarshal(config, &project); err != nil {
		return err
	}
	picture, err := os.ReadFile("frontend/public/brand/yunxianxia.png")
	if err != nil {
		return err
	}
	img, err := png.Decode(bytes.NewReader(picture))
	if err != nil {
		return err
	}
	icon, err := winres.NewIconFromResizedImage(img, []int{256, 128, 64, 48, 32, 24, 16})
	if err != nil {
		return err
	}
	var resources winres.ResourceSet
	// Wails looks up the icon group with resource ID 3.
	if err := resources.SetIcon(winres.ID(3), icon); err != nil {
		return err
	}
	var details version.Info
	details.SetProductVersion(project.Info.Version)
	details.SetFileVersion(project.Info.Version)
	for key, value := range map[string]string{
		version.ProductName: project.Info.Name, version.FileDescription: project.Info.Name,
		version.OriginalFilename: project.Output + ".exe",
	} {
		if err := details.Set(version.LangDefault, key, value); err != nil {
			return err
		}
	}
	resources.SetVersionInfo(details)
	var object bytes.Buffer
	if err := resources.WriteObject(&object, winres.ArchAMD64); err != nil {
		return err
	}
	return os.WriteFile(output, object.Bytes(), 0644)
}
