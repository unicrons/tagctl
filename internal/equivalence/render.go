package equivalence

import (
	"fmt"
	"strings"
)

// Tagged reports whether tagctl tags at least one of the services.
func Tagged(services []Service) bool {
	for _, s := range services {
		if s.Type != "" {
			return true
		}
	}
	return false
}

// Markdown renders the table of docs/providers/equivalence.mdx: a summary,
// one table per category, then the resource classes.
func Markdown() string {
	var b strings.Builder
	b.WriteString("| Category | AWS types | GCP tagged | Azure tagged |\n|---|---|---|---|\n")
	var total, totalGCP, totalAzure int
	for _, category := range Categories {
		var count, gcp, azure int
		for _, e := range Entries {
			if e.Category != category {
				continue
			}
			count++
			if Tagged(e.GCP) {
				gcp++
			}
			if Tagged(e.Azure) {
				azure++
			}
		}
		total, totalGCP, totalAzure = total+count, totalGCP+gcp, totalAzure+azure
		fmt.Fprintf(&b, "| [%s](#%s) | %d | %d | %d |\n", category, anchor(category), count, gcp, azure)
	}
	fmt.Fprintf(&b, "| **Total** | **%d** | **%d** | **%d** |\n", total, totalGCP, totalAzure)

	for _, category := range Categories {
		fmt.Fprintf(&b, "\n## %s\n\n| AWS | GCP | Azure |\n|---|---|---|\n", category)
		for _, e := range Entries {
			if e.Category != category {
				continue
			}
			class := ""
			if name := ClassOf(e.AWS); name != "" {
				class = fmt.Sprintf("<br/>[`%s%s`](#%s)", ClassPrefix, name, anchor("class "+name))
			}
			fmt.Fprintf(&b, "| %s<br/>`%s`%s | %s | %s |\n", e.AWSName, e.AWS, class, cell(e.GCP), cell(e.Azure))
		}
	}

	b.WriteString("\n## Resource classes\n\n")
	b.WriteString("Each class gathers the AWS types above that do the same job and their counterparts, so a\n")
	b.WriteString("`class:<name>` pattern covers them on every cloud. A related service marked *outside the\n")
	b.WriteString("class* in the tables is left out, because its type also holds other kinds of resource.\n")
	for _, c := range Classes() {
		fmt.Fprintf(&b, "\n### class %s\n\n%s.\n\n| AWS | GCP | Azure |\n|---|---|---|\n| %s | %s | %s |\n",
			c.Name, c.Description, typeList(c.AWS), typeList(c.GCP), typeList(c.Azure))
	}
	return b.String()
}

// typeList lists types one per line, or a dash for none.
func typeList(types []string) string {
	if len(types) == 0 {
		return "–"
	}
	parts := make([]string, len(types))
	for i, t := range types {
		parts[i] = "`" + t + "`"
	}
	return strings.Join(parts, "<br/>")
}

// cell lists the services of one cloud, one per line.
func cell(services []Service) string {
	parts := make([]string, len(services))
	for i, s := range services {
		switch {
		case s.Type == "":
			parts[i] = fmt.Sprintf("✗ %s: %s", s.Name, s.Note)
		case s.Outside:
			parts[i] = fmt.Sprintf("✓ %s `%s` (%s; outside the class)", s.Name, s.Type, s.Note)
		case s.Note != "":
			parts[i] = fmt.Sprintf("✓ %s `%s` (%s)", s.Name, s.Type, s.Note)
		default:
			parts[i] = fmt.Sprintf("✓ %s `%s`", s.Name, s.Type)
		}
	}
	return strings.Join(parts, "<br/>")
}

// anchor is the heading id Mintlify gives a category.
func anchor(heading string) string {
	return strings.ReplaceAll(strings.ToLower(heading), " ", "-")
}
