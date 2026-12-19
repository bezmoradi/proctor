#![allow(dead_code)]

#[allow(clippy::unwrap_used)]
fn first(v: Vec<u8>) -> u8 {
    *v.first().unwrap()
}

fn disallow(x: u8) -> u8 {
    x
}
