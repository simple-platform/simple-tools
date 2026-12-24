# Contextualizer

CLI tool that scans a project directory, applies ignore rules, and writes consolidated source files for LLM context windows.

## Installation

Install or run via npm without Go installed (downloads the binary for your OS and architecture):

```bash
npx @simpleplatform/contextualizer
npm install -g @simpleplatform/contextualizer
```

Or build from source:

```bash
git clone https://github.com/simple-platform/simple-tools.git
cd simple-tools/tools/contextualizer
go build -o contextualizer ./cmd/contextualizer
```

## Usage

1. Generate a default `contextualizer.json`:

   ```bash
   contextualizer --init
   ```

2. Run the interactive selector (`Space` toggles directories, `Enter` confirms, then choose multiple files or a single file):

   ```bash
   contextualizer
   ```

Output is written to `.context/` by default.

## Configuration

Edit `contextualizer.json` to set output location, top-level roots, and ignore patterns:

```json
{
  "outputDir": ".context",
  "topLevelDirs": ["src", "pkg"],
  "ignore": [
    "node_modules/",
    "dist/",
    "*.log",
    "secret.txt"
  ]
}
```

## License

Apache 2.0
