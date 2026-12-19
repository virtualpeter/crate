package gobom

// Generate is equivalent to WriteFullBOM and preserves source ownership.
func Generate(inputDir, outputPath string) error {
	return WriteFullBOM(inputDir, outputPath)
}
