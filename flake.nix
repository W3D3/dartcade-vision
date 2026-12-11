{
  description = "dartcade-vision: dart detection and camera calibration for dartcade";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixpkgs-unstable";

  outputs = { nixpkgs, ... }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" ];
      forAll = f: nixpkgs.lib.genAttrs systems (s: f nixpkgs.legacyPackages.${s});
    in {
      devShells = forAll (pkgs: {
        # The `opencv` crate links system OpenCV via pkg-config and runs bindgen, which needs libclang.
        default = pkgs.mkShell {
          packages = [
            pkgs.rustc
            pkgs.cargo
            pkgs.rust-analyzer
            pkgs.clippy
            pkgs.pkg-config
            pkgs.opencv
            pkgs.clang
            pkgs.llvmPackages.libclang
            pkgs.cmake # scripts/with-static-opencv.sh
            pkgs.ninja
            pkgs.go # go/
            pkgs.nodejs_22 # ui/
            pkgs.ffmpeg # the station's cameras
          ];
          LIBCLANG_PATH = "${pkgs.llvmPackages.libclang.lib}/lib";
          # the build scripts load libclang at run time (cargo clippy needs it on the path)
          LD_LIBRARY_PATH = "${pkgs.llvmPackages.libclang.lib}/lib";
        };
      });
    };
}
