// Conventional Commits; types and scopes are documented in CONTRIBUTING.md.
export default {
  extends: ["@commitlint/config-conventional"],
  // Dependabot writes "build(deps): Bump ..." with a capital B, which
  // subject-case refuses; its commits and PR titles are not ours to fix.
  ignores: [(message) => /^build\(deps(-dev)?\): Bump /.test(message)],
  rules: {
    "body-max-line-length": [0],
    // In step with the scope table in CONTRIBUTING.md.
    "scope-enum": [
      2,
      "always",
      [
        "player",
        "slim",
        "decode",
        "audio",
        "menubar",
        "lms",
        "brassy",
        "macui",
        "version",
        "docs",
        "deps",
        "ci",
        "release",
      ],
    ],
  },
};
