// Command generate-cities regenerates source/assets/cities-europe.json from
// the GeoNames cities5000 dump.
//
// Usage:
//
//	generate-cities [--input FILE|ZIP] [--output FILE] [--url URL]
//
// Without --input the archive is downloaded from GeoNames. The input may also
// be a local .zip archive or the extracted cities5000.txt file.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"

	"wifimap-toolchain/internal/cities"
)

const usageText = `generate-cities - regenerate the embedded European city index

Usage:
  generate-cities [--input FILE|ZIP] [--output FILE] [--url URL]

Options:
  --input FILE|ZIP   local cities5000.txt or .zip (default: download)
  --output FILE      destination JSON (default: ` + cities.DefaultOutput + `)
  --url URL          GeoNames archive URL (default: ` + cities.DefaultURL + `)

The GeoNames data is licensed CC BY 4.0.
`

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	flags := flag.NewFlagSet("generate-cities", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	input := flags.String("input", "", "local cities5000.txt or .zip (default: download)")
	output := flags.String("output", cities.DefaultOutput, "destination JSON file")
	url := flags.String("url", cities.DefaultURL, "GeoNames archive URL")
	flags.Usage = func() {
		fmt.Fprint(flags.Output(), usageText)
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "generate-cities: unexpected arguments: %v\n", flags.Args())
		return 2
	}
	if *input == "" {
		fmt.Println("downloading", *url)
	}

	reader, err := cities.OpenInput(*input, *url)
	if err != nil {
		fmt.Fprintf(os.Stderr, "generate-cities: %v\n", err)
		return 1
	}
	defer reader.Close()

	index, err := cities.Parse(reader)
	if err != nil {
		fmt.Fprintf(os.Stderr, "generate-cities: %v\n", err)
		return 1
	}

	file, err := os.Create(*output)
	if err != nil {
		fmt.Fprintf(os.Stderr, "generate-cities: %v\n", err)
		return 1
	}
	if err := cities.Write(file, index); err != nil {
		file.Close()
		fmt.Fprintf(os.Stderr, "generate-cities: write %s: %v\n", *output, err)
		return 1
	}
	if err := file.Close(); err != nil {
		fmt.Fprintf(os.Stderr, "generate-cities: write %s: %v\n", *output, err)
		return 1
	}

	fmt.Printf("wrote %d cities to %s\n", len(index), *output)
	return 0
}
