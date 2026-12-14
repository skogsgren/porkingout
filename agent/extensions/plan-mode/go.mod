module example.com/plan-mode

go 1.26

// Pig resolves this requirement to the version-matched staged SDK at build time.
require github.com/MichaelKinsy/PiG/extensions/sdk v0.0.0

require example.com/readonly v0.0.0

replace example.com/readonly => ../../lib/readonly
