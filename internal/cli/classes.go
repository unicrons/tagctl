package cli

import (
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/unicrons/tagctl/internal/equivalence"
)

const flagClassType = "type"

var classesCmd = &cobra.Command{
	Use:   "classes [class...]",
	Short: "List the resource classes that match a kind of resource on every cloud",
	Long: `List the resource classes: kinds of resource, such as object_storage or
relational_database, with their Terraform types on AWS, GCP and Azure.

A class: pattern takes a class wherever a resource type glob is accepted:
rules (resource), ignore.resources and scan --resource-type. class:object_storage
matches aws_s3_bucket, google_storage_bucket and azurerm_storage_account, and
the name after class: is a glob, so class:*_database matches every database
class.

With class names (or globs) as arguments, prints the types of those classes.
With --type, prints the classes a resource type belongs to.`,
	Example: `  # Every class, with its number of types on each cloud
  tagctl classes

  # The types of one class, or of every class a glob matches
  tagctl classes object_storage
  tagctl classes '*_database'

  # The classes a type belongs to
  tagctl classes --type google_storage_bucket

  # Every class and its types, for a script
  tagctl classes -o json`,
	RunE: runClasses,
}

func init() {
	classesCmd.Flags().String(flagClassType, "", "list the classes this resource type belongs to")
	rootCmd.AddCommand(classesCmd)
}

// classJSON is one class in the JSON output.
type classJSON struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Pattern     string   `json:"pattern"`
	AWS         []string `json:"aws"`
	GCP         []string `json:"gcp"`
	Azure       []string `json:"azure"`
}

func runClasses(cmd *cobra.Command, args []string) error {
	format, err := outputFormatFor(cmd, formatTable, formatJSON)
	if err != nil {
		return err
	}
	resourceType, _ := cmd.Flags().GetString(flagClassType)
	if resourceType != "" && len(args) > 0 {
		return fmt.Errorf("--%s cannot be combined with class names", flagClassType)
	}
	classes, err := selectClasses(args, resourceType)
	if err != nil {
		return err
	}

	if format == formatJSON {
		out := make([]classJSON, len(classes))
		for i, c := range classes {
			out[i] = classJSON{Name: c.Name, Description: c.Description, Pattern: equivalence.ClassPrefix + c.Name,
				AWS: nonNil(c.AWS), GCP: nonNil(c.GCP), Azure: nonNil(c.Azure)}
		}
		return printJSON(out)
	}
	if len(args) > 0 || resourceType != "" {
		printClassTypes(os.Stdout, classes)
		return nil
	}
	printClassSummary(os.Stdout, classes)
	return nil
}

// selectClasses picks the classes the arguments name (globs over class
// names), the classes holding resourceType, or every class.
func selectClasses(patterns []string, resourceType string) ([]equivalence.Class, error) {
	all := equivalence.Classes()
	if resourceType != "" {
		var holding []equivalence.Class
		for _, c := range all {
			if slices.Contains(c.Types(), resourceType) {
				holding = append(holding, c)
			}
		}
		if len(holding) == 0 {
			return nil, fmt.Errorf("%s belongs to no resource class: tagctl classes lists them, and the cross-cloud equivalence page says why a type has none", printable(resourceType))
		}
		return holding, nil
	}
	if len(patterns) == 0 {
		return all, nil
	}
	var selected []equivalence.Class
	for _, pattern := range patterns {
		pattern = strings.TrimPrefix(pattern, equivalence.ClassPrefix)
		if err := equivalence.ValidatePattern(equivalence.ClassPrefix + pattern); err != nil {
			return nil, err
		}
		for _, c := range all {
			if matched, _ := path.Match(pattern, c.Name); matched && !slices.ContainsFunc(selected, func(s equivalence.Class) bool { return s.Name == c.Name }) {
				selected = append(selected, c)
			}
		}
	}
	return selected, nil
}

// printClassSummary prints one line per class with its number of types on
// each cloud.
func printClassSummary(w io.Writer, classes []equivalence.Class) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "CLASS\tAWS\tGCP\tAZURE\tDESCRIPTION")
	for _, c := range classes {
		_, _ = fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%s\n", c.Name, len(c.AWS), len(c.GCP), len(c.Azure), c.Description)
	}
	_ = tw.Flush()
	_, _ = fmt.Fprintf(w, "\n%d classes. Use one in a resource pattern as class:<name>; tagctl classes <name> lists its types.\n", len(classes))
}

// printClassTypes prints the types of each class, by cloud.
func printClassTypes(w io.Writer, classes []equivalence.Class) {
	for i, c := range classes {
		if i > 0 {
			_, _ = fmt.Fprintln(w)
		}
		_, _ = fmt.Fprintf(w, "%s%s: %s\n", equivalence.ClassPrefix, c.Name, c.Description)
		for _, cloud := range []struct {
			name  string
			types []string
		}{{equivalence.NameAWS, c.AWS}, {equivalence.NameGCP, c.GCP}, {equivalence.NameAzure, c.Azure}} {
			list := "none"
			if len(cloud.types) > 0 {
				list = strings.Join(cloud.types, ", ")
			}
			_, _ = fmt.Fprintf(w, "  %-6s %s\n", cloud.name, list)
		}
	}
}

func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}
