# Contributing To AxiomDAM

Thank you for your interest in AxiomDAM.

## Project Scope And Maintenance

AxiomDAM is a **single-owner, single-instance** creative asset library. Please review [README.md](README.md) and [docs/ROADMAP.md](docs/ROADMAP.md) before starting work.

- This repository is maintained on a best-effort basis with no response-time or support SLA.
- Open an issue first before working on large features, schema changes, or scope additions (such as multi-user auth, cloud connectors, or new format decoders).
- Keep pull requests focused, small, and accompanied by tests.

## Local Verification

Run the standard checks before opening a pull request:

```sh
make check
make test
```

When modifying Postgres catalog or HTTP API code, also run the isolated integration tests with a disposable database:

```sh
AXIOMDAM_TEST_DATABASE_URL='postgres://axiomdam:YOUR_PASSWORD@localhost:54328/axiomdam?sslmode=disable' make test-integration
```

For desktop changes, run:

```sh
make desktop-test
make desktop-smoke
```

## Security Issues

Do not open a public issue for security vulnerabilities. Follow [SECURITY.md](SECURITY.md).

## Contributor License Terms

You retain the copyright to your contributions. By submitting a pull request, patch, or other contribution to this repository, you confirm that you have the legal right to submit it and you grant the AxiomDAM project maintainer a perpetual, worldwide, non-exclusive, royalty-free, irrevocable copyright and patent license to use, reproduce, modify, distribute, and relicense your contribution as part of AxiomDAM.

- Existing releases published under the [MIT License](LICENSE) remain MIT-licensed permanently.
- These terms allow the maintainer to distribute your contribution under the MIT License and preserve flexibility to ship future versions or optional editions under other terms if the project evolves.

If you cannot accept these terms, please do not submit code contributions; bug reports and discussions are still welcome.
