# Third-Party Components

AxiomDAM's MIT license does not relicense its dependencies. The exact dependency graph is locked in `go.mod`, `go.sum`, `desktop/go.mod`, `desktop/go.sum`, and `web/package-lock.json`.

Principal components:

| Component | License | Source |
| --- | --- | --- |
| Perkeep official Go libraries | Apache-2.0 | https://github.com/perkeep/perkeep |
| pgx | MIT | https://github.com/jackc/pgx |
| imaging | MIT | https://github.com/disintegration/imaging |
| cera PDF renderer | MIT | https://github.com/timzifer/cera |
| oksvg and rasterx | BSD-3-Clause | https://github.com/srwiley/oksvg and https://github.com/srwiley/rasterx |
| Cera standard-font subsets | Bitstream Vera Font License, GUST Font License (LPPL), and notices included by Cera | https://github.com/timzifer/cera/tree/v0.15.0/internal/stdfont; original license files are included in release archives |
| MyGo desktop framework | MIT | https://github.com/egoist/mygo |
| godotenv | MIT | https://github.com/joho/godotenv |
| Go extended libraries | BSD-3-Clause | https://go.googlesource.com/ |
| React / React DOM | MIT | https://github.com/facebook/react |
| Lucide icons | ISC | https://github.com/lucide-icons/lucide |
| Manrope | OFL-1.1 | https://github.com/sharanda/manrope |
| IBM Plex Mono | OFL-1.1 | https://github.com/IBM/plex |

Release archives and images include generated dependency license texts under `licenses/`. The license collector includes transitive Go dependencies, production npm dependencies, and bundled font licenses. Review the generated notices before distributing a modified build. PostgreSQL and container base images retain their own licenses and are distributed separately by their maintainers.