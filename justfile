set positional-arguments

repo := "vlang/v"
shots := "build/shots"

default:
    @just --list

# Run the app, e.g. `just run vlang/v --prs` or `just run https://github.com/vlang/v/pull/42`
run *args: native
    go run . "$@"

# Live reload while developing
dev:
    go tool mygo dev

# Build MyGo's SQLite for go test and go run: the replaced MyGo builds it from its Zig sources
native:
    go tool mygo native build -target host ./third_party/mygo/plugins/sqlite/internal/sqlitecore

# Vet and run the tests, which run the views without a window
test: native
    go vet ./...
    go tool mygo vet .
    go test ./...

# Render the list, detail and diff views with live data into build/shots
shots: native
    mkdir -p {{shots}}
    SNAP=$PWD/{{shots}} go test -run 'Screenshots|AnimFilm' -count=1 .
    @echo "Screenshots in {{shots}}"

# Fetch one page of a repository without a window
check repository=repo: native
    go run . {{repository}} --check

# Format the code
fmt:
    gofmt -w *.go

# Build ghui.app and a .dmg in build/
app:
    go tool mygo build

# Install ghui.app into ~/Applications, and the ghui command into ~/.local/bin
install: app
    mkdir -p ~/Applications ~/.local/bin
    rm -rf ~/Applications/ghui.app ~/Applications/Github.app
    cp -R build/darwin-$(go env GOARCH)/ghui.app ~/Applications/
    @if [ -e ~/.local/bin/ghui ] && [ ! -L ~/.local/bin/ghui ]; then echo "~/.local/bin/ghui exists and is not ghui's link; left as it is"; exit 1; fi
    ln -sf ~/Applications/ghui.app/Contents/MacOS/ghui ~/.local/bin/ghui
    @echo "ghui is $(command -v ghui || echo '~/.local/bin/ghui: add ~/.local/bin to PATH')"

# Build ghui.app for Apple silicon and upload its .dmg as the GitHub release of mygo.json's version
release: native
    go tool mygo build -platform darwin/arm64
    gh release create v$(sed -n 's/.*"version": "\(.*\)".*/\1/p' mygo.json) build/darwin-arm64/*.dmg --notes-file docs/release-notes.md --generate-notes

clean:
    rm -rf build

# Run with every frame slower than 30 ms logged to build/frames.log, to catch a stall
trace *args="vlang/v": native
    mkdir -p build
    MYGO_FRAME_STATS=30 go run . "$@" 2>&1 | tee build/frames.log

# Scroll a large pull request's diff headlessly and report the slowest frames
perf number="31692": native
    PERF={{number}} go test -run DiffScrollPerf -count=1 -v .
