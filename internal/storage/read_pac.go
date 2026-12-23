package storage

import (
	"io/fs"

	"github.com/gofiber/fiber/v2/log"
	"github.com/timeforaninja/pacserver/pkg/utils"
)

// ReadPACTemplates loads all PAC templates below root. Template names are
// slash-separated paths relative to root, matching how zones and routes reference them.
func ReadPACTemplates(fsys fs.FS, root string) ([]*PACTemplate, int, error) {
	return readPACTemplates(fsys, root)
}

func readPACTemplates(fsys fs.FS, root string, excluded ...string) ([]*PACTemplate, int, error) {
	pacFS, err := fs.Sub(fsys, root)
	if err != nil {
		log.Errorf("Invalid PAC directory %q: %v", root, err)
		return nil, 1, err
	}

	templates := make([]*PACTemplate, 0)
	problems := 0
	err = fs.WalkDir(pacFS, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		// Map files share the data directory but are not PAC templates.
		for _, skip := range excluded {
			if name == skip {
				return nil
			}
		}
		// Load each template independently so one bad PAC does not stop the rest.
		template, err := readPACTemplate(pacFS, name)
		if err != nil {
			log.Warnf("Unable to read PAC %q: %v", name, err)
			problems++
			return nil
		}
		templates = append(templates, template)
		return nil
	})
	if err != nil {
		log.Errorf("Failed to list PAC files in %q: %v", root, err)
		return nil, problems + 1, err
	}

	return templates, problems, nil
}

// readPACTemplate loads one PAC file and records its normalized name.
func readPACTemplate(fsys fs.FS, name string) (*PACTemplate, error) {
	// PAC files are served as plain text, so a raw read is enough here.
	fileBytes, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, err
	}

	return &PACTemplate{
		Filename: utils.NormalizePath(name),
		Content:  string(fileBytes),
	}, nil
}
