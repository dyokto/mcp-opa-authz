// Project-specific settings for the docs site. The rest of website/ is the shared
// template from dyokto/.github docs-site/; see site.config.example.mjs there.
export default {
  owner: 'dyokto',
  name: 'mcp-opa-authz',
  license: 'Apache-2.0',
  css: './src/styles/site.css',
  description:
    'An MCP server that answers authorization questions for LLM agents from Rego evaluated in-process by OPA, or from an OpenID AuthZEN 1.0 PDP.',
  tagline: ['Ask the policy,', 'not the model.'],
  pitch:
    'mcp-opa-authz gives an agent tools that answer "is this allowed?" from policy code: evaluate_policy runs Rego in-process with OPA and its network built-ins removed, and the AuthZEN tools ask the PDP that governs your system. A PDP that did not answer is reported as an error, never as a deny.',
  facts: ['Go', 'one static binary', 'MCP stdio', 'Apache-2.0'],
  status: {
    label: 'Pre-1.0 (v0.8.1).',
    text: 'Tool arguments and result fields may change before 1.0. Fixes land in the next tag and are not backported.',
  },
  primaryDoc: { slug: 'tools', label: 'Tools' },
  verify:
    'Each release has a cosign-signed checksum file and a CycloneDX SBOM per archive.',
  pages: [
    { src: 'docs/quickstart.md', slug: 'quickstart' },
    { src: 'README.md', slug: 'overview', title: 'Overview' },
    { src: 'docs/tools.md', slug: 'tools', group: 'Guides' },
    { src: 'docs/running.md', slug: 'running', group: 'Guides' },
    { src: 'examples/README.md', slug: 'examples', title: 'Example policies', group: 'Guides' },
    { src: 'docs/configuration.md', slug: 'configuration', group: 'Reference' },
    { src: 'docs/standards.md', slug: 'standards', group: 'Reference' },
    { src: 'docs/sandbox.md', slug: 'sandbox', group: 'Reference' },
    { src: 'CHANGELOG.md', slug: 'changelog', group: 'Project' },
    { src: 'SECURITY.md', slug: 'security', title: 'Security policy', group: 'Project' },
    { src: 'CONTRIBUTING.md', slug: 'contributing', title: 'Contributing', group: 'Project' },
    { src: 'RELEASING.md', slug: 'releasing', group: 'Project' },
  ],
  collapsed: ['Project'],
  quickstart: {
    setup: 'CGO_ENABLED=0 go build -o bin/ .',
    path: ['bin'],
    replace: [[/\bv?\d+\.\d+\.\d+\S*|\bdev\b/g, 'VERSION']],
  },
};
