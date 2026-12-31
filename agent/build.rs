//! Ícone e nome do programa no Windows. O objeto vem pronto para compilar sem o `windres`.

fn main() {
    println!("cargo:rerun-if-changed=assets/velodesk.res.o");
    let folder = std::env::var("CARGO_MANIFEST_DIR").unwrap();
    println!("cargo:rustc-link-arg-bins={folder}/assets/velodesk.res.o");
}
