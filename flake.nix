{
  description = "WFF — wir fahren Fahrrad: self-hosted cycling training tracker/coach";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
  };

  outputs = { self, nixpkgs }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" "aarch64-darwin" ];
      linuxSystems = [ "x86_64-linux" "aarch64-linux" ];
      # TimescaleDB is unfree in nixpkgs (Timescale License parts beside the Apache core); local dev needs it.
      forAllSystems = f: nixpkgs.lib.genAttrs systems (system: f (import nixpkgs {
        inherit system;
        config.allowUnfree = true;
      }));
    in
    {
      # nix build .#backend (PWA embedded), .#frontend (static PWA alone), .#docker (Linux only)
      packages = forAllSystems (pkgs:
        let
          backend = pkgs.buildGo126Module { # as in Dockerfile and CI
            pname = "wff-backend";
            version = "0.1.0";
            src = ./backend;
            vendorHash = "sha256-LDoS2NjPlEFeaA87sn/0ens4uzPknI+uYWQHqtmZETg=";

            # internal/webui/dist is a placeholder so the module compiles alone; the real build replaces it.
            preBuild = ''
              rm -rf internal/webui/dist
              cp -r ${frontend} internal/webui/dist
            '';
          };

          frontend = pkgs.stdenvNoCC.mkDerivation (finalAttrs: {
            pname = "wff-frontend";
            version = "0.1.0";
            src = ./frontend;

            pnpmDeps = pkgs.fetchPnpmDeps {
              pnpm = pkgs.pnpm_11;
              inherit (finalAttrs) pname version src;
              fetcherVersion = 4;
              hash = "sha256-JghUFE7luAoBppFwWNn8yNxFfjOtY9YEG6eeb3Zo6KM=";
            };

            nativeBuildInputs = [ pkgs.nodejs_22 pkgs.pnpm_11 pkgs.pnpmConfigHook ];

            buildPhase = ''
              runHook preBuild
              pnpm build
              runHook postBuild
            '';

            installPhase = ''
              runHook preInstall
              cp -r build "$out"
              runHook postInstall
            '';
          });
        in
        { inherit backend frontend; }
        // nixpkgs.lib.optionalAttrs (builtins.elem pkgs.stdenv.hostPlatform.system linuxSystems) {
          docker = pkgs.dockerTools.buildLayeredImage {
            name = "wff-backend";
            tag = "latest";
            contents = [ backend ];
            config = {
              Cmd = [ "${backend}/bin/wff" ];
              ExposedPorts = { "8080/tcp" = { }; };
            };
          };
        });

      # Development shell: nix develop
      devShells = forAllSystems (pkgs:
        let
          # Only postgres/pgx5: nixpkgs' go-migrate builds every driver, and snowflake's CA init panics here.
          go-migrate-postgres = pkgs.go-migrate.overrideAttrs (_: { tags = [ "postgres" "pgx5" ]; });
          # postgresql_16 with TimescaleDB for local hypertable development without Docker.
          postgresqlWithTimescale = pkgs.postgresql_16.withPackages (ps: [ ps.timescaledb ]);
        in
        {
          default = pkgs.mkShell {
            name = "wff-dev";

            packages = with pkgs; [
              # Backend (Go)
              go_1_26
              gopls
              gotools # goimports and more
              go-tools # staticcheck

              # Frontend (SvelteKit / PWA)
              nodejs_22
              pnpm_11

              # Database (local, with the TimescaleDB extension)
              postgresqlWithTimescale
              go-migrate-postgres

              # Tools
              just
              git
              docker-compose
            ];

            shellHook = ''
              echo "WFF devShell — Go $(go version | awk '{print $3}'), Node $(node --version), $(psql --version)"
              # Local Postgres instance in the project folder, ignored by git
              export PGDATA="$PWD/.pgdata"
              export DATABASE_URL="postgres://wff:wff@localhost:5432/wff?sslmode=disable"
            '';
          };
        });

      formatter = forAllSystems (pkgs: pkgs.nixpkgs-fmt);
    };
}
