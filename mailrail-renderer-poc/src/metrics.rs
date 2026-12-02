//! Comparable numbers for two rasters, and what each one does and does not say.
//!
//! A visual comparison of two different renderers is not a single number. Glyph
//! antialiasing differs on every glyph, so a global SSIM of two text-heavy
//! screens is dominated by text rendering, not by layout. This module therefore
//! reports several measurements that answer different questions, and the report
//! says which one decides what:
//!
//! * **Pixel difference**: exact, any channel — how much of the raster differs
//!   at all. Blunt, and only one input.
//! * **SSIM**: global structural similarity over 8x8 windows of the luma plane.
//!   Sensitive to structure and contrast, still not an acceptance criterion on
//!   its own.
//! * **Ink profiles**: how much ink (dark pixels) each image row and column
//!   holds, and the Pearson correlation between the two profiles. A vertically
//!   shifted row, a table that collapsed or a block that moved changes the
//!   profile even when every glyph is drawn differently.
//! * **Region statistics**: mean colour of a rectangle in both rasters, which is
//!   how an image box is checked: an empty band and a drawn image have very
//!   different means, and identical bytes give identical means.
//! * **Run agreement**: for a text box one engine reports, does the other
//!   engine's raster have ink in it. This is the measured link between one
//!   engine's geometry and the other's pixels, without pretending either can
//!   export the other's layout.
//!
//! Nothing here guesses: a measurement that cannot be made is `None`.

use crate::render::Raster;

/// A rectangle in raster coordinates.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct Region {
    pub x: u32,
    pub y: u32,
    pub width: u32,
    pub height: u32,
}

impl Region {
    /// Clamp a fractional box from the geometry to whole pixels inside the
    /// raster.
    pub fn from_box(x: f64, y: f64, width: f64, height: f64, raster: &Raster) -> Option<Region> {
        if !(x.is_finite() && y.is_finite() && width.is_finite() && height.is_finite()) {
            return None;
        }
        // A zero-size box has no region to measure. Sampling a one-pixel slice
        // of it would report a number that is not the region's.
        if width <= 0.0 || height <= 0.0 {
            return None;
        }
        let left = x.max(0.0).floor() as u32;
        let top = y.max(0.0).floor() as u32;
        let right = ((x + width).ceil().max(0.0) as u32).min(raster.width);
        let bottom = ((y + height).ceil().max(0.0) as u32).min(raster.height);
        if right <= left || bottom <= top {
            return None;
        }
        Some(Region {
            x: left,
            y: top,
            width: right - left,
            height: bottom - top,
        })
    }

    pub fn area(&self) -> u64 {
        u64::from(self.width) * u64::from(self.height)
    }
}

/// Bounding box of the pixels that differ, as `(left, top, right, bottom)`.
pub type Bounds = (u32, u32, u32, u32);

/// Exact pixel difference between two rasters of the same size.
#[derive(Debug, Clone, PartialEq)]
pub struct PixelDifference {
    pub width: u32,
    pub height: u32,
    /// Pixels whose RGBA differs in any channel.
    pub different: u64,
    pub total: u64,
    /// `different / total`, or `None` for an empty raster.
    pub fraction: Option<f64>,
    pub bounds: Option<Bounds>,
    /// Pixels that differ by more than 8 in any channel: it survives
    /// antialiasing noise, so it is the number to read for layout questions.
    pub different_beyond_noise: u64,
}

/// Compare two rasters pixel by pixel. Different sizes are an error, because a
/// comparison of two different viewports would be meaningless.
pub fn pixel_difference(a: &Raster, b: &Raster) -> Result<PixelDifference, String> {
    if (a.width, a.height) != (b.width, b.height) {
        return Err(format!(
            "metrics: cannot compare {}x{} with {}x{}",
            a.width, a.height, b.width, b.height
        ));
    }
    let mut different = 0_u64;
    let mut beyond = 0_u64;
    let mut bounds: Option<Bounds> = None;
    for y in 0..a.height {
        for x in 0..a.width {
            let index = ((y * a.width + x) * 4) as usize;
            let left = &a.rgba[index..index + 4];
            let right = &b.rgba[index..index + 4];
            if left == right {
                continue;
            }
            different += 1;
            let far = left
                .iter()
                .zip(right.iter())
                .any(|(l, r)| l.abs_diff(*r) > 8);
            if far {
                beyond += 1;
            }
            bounds = Some(match bounds {
                None => (x, y, x, y),
                Some((left, top, right_x, bottom)) => (
                    left.min(x),
                    top.min(y),
                    right_x.max(x),
                    bottom.max(y),
                ),
            });
        }
    }
    let total = u64::from(a.width) * u64::from(a.height);
    Ok(PixelDifference {
        width: a.width,
        height: a.height,
        different,
        total,
        fraction: (total > 0).then(|| different as f64 / total as f64),
        bounds,
        different_beyond_noise: beyond,
    })
}

/// SSIM constants for 8-bit luma: `C1 = (0.01*L)^2`, `C2 = (0.03*L)^2`.
const C1: f64 = (0.01 * 255.0) * (0.01 * 255.0);
const C2: f64 = (0.03 * 255.0) * (0.03 * 255.0);

/// Global SSIM between two rasters, over 8x8 windows of the luma plane.
///
/// Windows are averaged with equal weight; a raster whose size is not a
/// multiple of 8 contributes a smaller window at the edge. Rasters of different
/// sizes are an error.
pub fn ssim(a: &Raster, b: &Raster) -> Result<f64, String> {
    if (a.width, a.height) != (b.width, b.height) {
        return Err(format!(
            "metrics: cannot compute SSIM for {}x{} and {}x{}",
            a.width, a.height, b.width, b.height
        ));
    }
    let luma_a = luma(a);
    let luma_b = luma(b);
    let width = a.width as usize;
    let height = a.height as usize;
    let mut sum = 0.0;
    let mut windows = 0_u64;
    let mut top = 0;
    while top < height {
        let mut left = 0;
        while left < width {
            let right = (left + 8).min(width);
            let bottom = (top + 8).min(height);
            sum += window_ssim(&luma_a, &luma_b, width, left, top, right, bottom);
            windows += 1;
            left += 8;
        }
        top += 8;
    }
    if windows == 0 {
        return Err("metrics: an empty raster has no SSIM".to_string());
    }
    Ok(sum / windows as f64)
}

fn window_ssim(
    a: &[f64],
    b: &[f64],
    stride: usize,
    left: usize,
    top: usize,
    right: usize,
    bottom: usize,
) -> f64 {
    let count = ((right - left) * (bottom - top)) as f64;
    let mut mean_a = 0.0;
    let mut mean_b = 0.0;
    for y in top..bottom {
        for x in left..right {
            mean_a += a[y * stride + x];
            mean_b += b[y * stride + x];
        }
    }
    mean_a /= count;
    mean_b /= count;

    let mut variance_a = 0.0;
    let mut variance_b = 0.0;
    let mut covariance = 0.0;
    for y in top..bottom {
        for x in left..right {
            let da = a[y * stride + x] - mean_a;
            let db = b[y * stride + x] - mean_b;
            variance_a += da * da;
            variance_b += db * db;
            covariance += da * db;
        }
    }
    let divisor = (count - 1.0).max(1.0);
    variance_a /= divisor;
    variance_b /= divisor;
    covariance /= divisor;

    let numerator = (2.0 * mean_a * mean_b + C1) * (2.0 * covariance + C2);
    let denominator = (mean_a * mean_a + mean_b * mean_b + C1) * (variance_a + variance_b + C2);
    if denominator == 0.0 {
        return 1.0;
    }
    numerator / denominator
}

/// The luma plane, Rec. 601 weights, in 0..=255.
fn luma(raster: &Raster) -> Vec<f64> {
    raster
        .rgba
        .chunks_exact(4)
        .map(|pixel| {
            0.299 * f64::from(pixel[0]) + 0.587 * f64::from(pixel[1]) + 0.114 * f64::from(pixel[2])
        })
        .collect()
}

/// Pearson correlation of two profiles, `None` when either has no variance.
fn correlation(a: &[f64], b: &[f64]) -> Option<f64> {
    if a.len() != b.len() || a.is_empty() {
        return None;
    }
    let count = a.len() as f64;
    let mean_a = a.iter().sum::<f64>() / count;
    let mean_b = b.iter().sum::<f64>() / count;
    let mut covariance = 0.0;
    let mut variance_a = 0.0;
    let mut variance_b = 0.0;
    for (left, right) in a.iter().zip(b.iter()) {
        covariance += (left - mean_a) * (right - mean_b);
        variance_a += (left - mean_a) * (left - mean_a);
        variance_b += (right - mean_b) * (right - mean_b);
    }
    if variance_a <= 0.0 || variance_b <= 0.0 {
        return None;
    }
    Some(covariance / (variance_a.sqrt() * variance_b.sqrt()))
}

/// Ink per row and per column: a pixel counts as ink when its luma is below
/// `threshold`, which is what text, borders and image edges look like.
#[derive(Debug, Clone, PartialEq)]
pub struct InkProfiles {
    pub rows: Vec<f64>,
    pub columns: Vec<f64>,
}

/// Ink profiles of one raster.
pub fn ink_profiles(raster: &Raster, threshold: f64) -> InkProfiles {
    let mut rows = vec![0.0; raster.height as usize];
    let mut columns = vec![0.0; raster.width as usize];
    for y in 0..raster.height as usize {
        for x in 0..raster.width as usize {
            let index = (y * raster.width as usize + x) * 4;
            let pixel = &raster.rgba[index..index + 4];
            let value = 0.299 * f64::from(pixel[0])
                + 0.587 * f64::from(pixel[1])
                + 0.114 * f64::from(pixel[2]);
            if value < threshold {
                rows[y] += 1.0;
                columns[x] += 1.0;
            }
        }
    }
    InkProfiles { rows, columns }
}

/// How the ink distribution of two rasters agrees.
#[derive(Debug, Clone, PartialEq)]
pub struct InkAgreement {
    /// Pearson correlation of the per-row ink counts.
    pub rows: Option<f64>,
    /// Pearson correlation of the per-column ink counts.
    pub columns: Option<f64>,
    /// Vertical shift in pixels that maximises the row correlation, searched
    /// within [`MAX_SHIFT`]. `None` when neither profile has variance.
    pub best_row_shift: Option<i32>,
    /// Row correlation at [`InkAgreement::best_row_shift`].
    pub rows_at_best_shift: Option<f64>,
    /// Horizontal shift in pixels that maximises the column correlation.
    pub best_column_shift: Option<i32>,
    /// Column correlation at [`InkAgreement::best_column_shift`].
    pub columns_at_best_shift: Option<f64>,
    /// Total ink pixels in each raster.
    pub ink_left: f64,
    pub ink_right: f64,
    /// The luma threshold used, so the number can be reproduced.
    pub threshold: f64,
}

/// The largest shift, in pixels, the shift search considers.
pub const MAX_SHIFT: u32 = 16;

/// The shift that maximises the correlation of two profiles, and that value.
///
/// A positive shift means `b`'s profile is `shift` pixels further down (or to
/// the right) than `a`'s: content moved, and by how much is measurable instead
/// of guessed.
fn best_shift(left: &[f64], right: &[f64]) -> Option<(i32, f64)> {
    if left.len() != right.len() || left.is_empty() {
        return None;
    }
    let mut best: Option<(i32, f64)> = None;
    let limit = MAX_SHIFT.min(left.len() as u32 - 1);
    for shift in -(limit as i32)..=(limit as i32) {
        let (a_slice, b_slice) = if shift >= 0 {
            let shift = shift as usize;
            (&left[..left.len() - shift], &right[shift..])
        } else {
            let shift = (-shift) as usize;
            (&left[shift..], &right[..right.len() - shift])
        };
        let Some(value) = correlation(a_slice, b_slice) else {
            continue;
        };
        match best {
            Some((_, best_value)) if best_value >= value => {}
            _ => best = Some((shift, value)),
        }
    }
    best
}

/// Correlate the ink profiles of two rasters of the same size.
pub fn ink_agreement(a: &Raster, b: &Raster, threshold: f64) -> Result<InkAgreement, String> {
    if (a.width, a.height) != (b.width, b.height) {
        return Err(format!(
            "metrics: cannot correlate {}x{} with {}x{}",
            a.width,
            a.height,
            b.width,
            b.height
        ));
    }
    let left = ink_profiles(a, threshold);
    let right = ink_profiles(b, threshold);
    let rows_best = best_shift(&left.rows, &right.rows);
    let columns_best = best_shift(&left.columns, &right.columns);
    Ok(InkAgreement {
        rows: correlation(&left.rows, &right.rows),
        columns: correlation(&left.columns, &right.columns),
        best_row_shift: rows_best.map(|(shift, _)| shift),
        rows_at_best_shift: rows_best.map(|(_, value)| value),
        best_column_shift: columns_best.map(|(shift, _)| shift),
        columns_at_best_shift: columns_best.map(|(_, value)| value),
        ink_left: left.rows.iter().sum(),
        ink_right: right.rows.iter().sum(),
        threshold,
    })
}

/// A raster composited over an opaque white canvas.
///
/// Blitz paints nothing where a document declares no background, so its raster
/// keeps transparent pixels; Chromium paints the canvas white. Comparing the
/// two means comparing what a reader sees, which is both of them over the same
/// paper. The transparent pixel count is reported separately, so the decision is
/// visible instead of hidden by the composite.
pub fn over_white(raster: &Raster) -> Raster {
    let mut rgba = Vec::with_capacity(raster.rgba.len());
    for pixel in raster.rgba.chunks_exact(4) {
        let alpha = u32::from(pixel[3]);
        for channel in &pixel[..3] {
            let value = (u32::from(*channel) * alpha + 255 * (255 - alpha)) / 255;
            rgba.push(value.min(255) as u8);
        }
        rgba.push(255);
    }
    Raster {
        width: raster.width,
        height: raster.height,
        rgba,
    }
}

/// How many pixels are not fully opaque.
pub fn transparent_pixels(raster: &Raster) -> u64 {
    raster
        .rgba
        .chunks_exact(4)
        .filter(|pixel| pixel[3] != 0xff)
        .count() as u64
}

/// Bounding box of the ink pixels inside `region`: `(left, top, right, bottom)`
/// in raster coordinates.
///
/// This is how the extent of a piece of text is compared without an exported
/// layout: the box a heading's glyphs actually cover in one raster and in the
/// other.
pub fn ink_bounds(raster: &Raster, region: Region, threshold: f64) -> Option<Bounds> {
    let mut bounds: Option<Bounds> = None;
    for y in region.y..(region.y + region.height).min(raster.height) {
        for x in region.x..(region.x + region.width).min(raster.width) {
            let index = ((y * raster.width + x) * 4) as usize;
            let value = 0.299 * f64::from(raster.rgba[index])
                + 0.587 * f64::from(raster.rgba[index + 1])
                + 0.114 * f64::from(raster.rgba[index + 2]);
            if value >= threshold {
                continue;
            }
            bounds = Some(match bounds {
                None => (x, y, x, y),
                Some((left, top, right, bottom)) => (
                    left.min(x),
                    top.min(y),
                    right.max(x),
                    bottom.max(y),
                ),
            });
        }
    }
    bounds
}

/// Mean colour of a region in one raster.
#[derive(Debug, Clone, Copy, PartialEq)]
pub struct RegionMean {
    pub red: f64,
    pub green: f64,
    pub blue: f64,
    pub alpha: f64,
    /// Mean absolute difference from pure white, 0..=255: 0 for a white area,
    /// larger for anything drawn.
    pub darkness: f64,
}

/// Mean colour of `region` in `raster`, or `None` when it holds no pixel.
pub fn region_mean(raster: &Raster, region: Region) -> Option<RegionMean> {
    let mut red = 0.0;
    let mut green = 0.0;
    let mut blue = 0.0;
    let mut alpha = 0.0;
    let mut count = 0.0;
    for y in region.y..(region.y + region.height) {
        if y >= raster.height {
            break;
        }
        for x in region.x..(region.x + region.width) {
            if x >= raster.width {
                break;
            }
            let index = ((y * raster.width + x) * 4) as usize;
            red += f64::from(raster.rgba[index]);
            green += f64::from(raster.rgba[index + 1]);
            blue += f64::from(raster.rgba[index + 2]);
            alpha += f64::from(raster.rgba[index + 3]);
            count += 1.0;
        }
    }
    if count == 0.0 {
        return None;
    }
    let red = red / count;
    let green = green / count;
    let blue = blue / count;
    Some(RegionMean {
        red,
        green,
        blue,
        alpha: alpha / count,
        darkness: (255.0 - red).abs().max((255.0 - green).abs()).max((255.0 - blue).abs()),
    })
}

/// Mean absolute per-channel difference between the same region of two rasters.
pub fn region_difference(a: &Raster, b: &Raster, region: Region) -> Option<f64> {
    if (a.width, a.height) != (b.width, b.height) {
        return None;
    }
    let mut total = 0.0;
    let mut count = 0.0;
    for y in region.y..(region.y + region.height) {
        if y >= a.height {
            break;
        }
        for x in region.x..(region.x + region.width) {
            if x >= a.width {
                break;
            }
            let index = ((y * a.width + x) * 4) as usize;
            for channel in 0..4 {
                total += f64::from(a.rgba[index + channel].abs_diff(b.rgba[index + channel]));
            }
            count += 4.0;
        }
    }
    (count > 0.0).then(|| total / count)
}

/// Whether a region holds ink, as a fraction of its pixels.
pub fn region_ink(raster: &Raster, region: Region, threshold: f64) -> Option<f64> {
    let mut ink = 0.0;
    let mut count = 0.0;
    for y in region.y..(region.y + region.height) {
        if y >= raster.height {
            break;
        }
        for x in region.x..(region.x + region.width) {
            if x >= raster.width {
                break;
            }
            let index = ((y * raster.width + x) * 4) as usize;
            let value = 0.299 * f64::from(raster.rgba[index])
                + 0.587 * f64::from(raster.rgba[index + 1])
                + 0.114 * f64::from(raster.rgba[index + 2]);
            if value < threshold {
                ink += 1.0;
            }
            count += 1.0;
        }
    }
    (count > 0.0).then(|| ink / count)
}

/// A difference raster: the per-pixel absolute difference, amplified, so a
/// reader can see where two renders disagree.
pub fn difference_image(a: &Raster, b: &Raster) -> Result<Raster, String> {
    if (a.width, a.height) != (b.width, b.height) {
        return Err(format!(
            "metrics: cannot difference {}x{} with {}x{}",
            a.width, a.height, b.width, b.height
        ));
    }
    let mut rgba = Vec::with_capacity(a.rgba.len());
    for (left, right) in a.rgba.chunks_exact(4).zip(b.rgba.chunks_exact(4)) {
        let mut pixel = [0_u8; 4];
        for channel in 0..3 {
            // Four times the difference, clamped: the amplified view shows a
            // one-step antialiasing difference without hiding it.
            pixel[channel] = (left[channel].abs_diff(right[channel]) as u32 * 4).min(255) as u8;
        }
        pixel[3] = 255;
        rgba.extend_from_slice(&pixel);
    }
    Ok(Raster {
        width: a.width,
        height: a.height,
        rgba,
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    fn solid(width: u32, height: u32, color: [u8; 4]) -> Raster {
        Raster {
            width,
            height,
            rgba: color.repeat((width * height) as usize),
        }
    }

    fn half(width: u32, height: u32, left: [u8; 4], right: [u8; 4]) -> Raster {
        let mut rgba = Vec::with_capacity((width * height * 4) as usize);
        for _y in 0..height {
            for x in 0..width {
                let color = if x < width / 2 { left } else { right };
                rgba.extend_from_slice(&color);
            }
        }
        Raster {
            width,
            height,
            rgba,
        }
    }

    #[test]
    fn identical_rasters_have_no_difference_and_perfect_ssim() {
        let a = half(16, 8, [0, 0, 0, 255], [255, 255, 255, 255]);
        let b = a.clone();
        let difference = pixel_difference(&a, &b).expect("same size");
        assert_eq!(difference.different, 0);
        assert_eq!(difference.bounds, None);
        assert_eq!(difference.fraction, Some(0.0));
        assert!((ssim(&a, &b).expect("same size") - 1.0).abs() < 1e-9);

        let ink = ink_agreement(&a, &b, 128.0).expect("same size");
        assert_eq!(ink.rows, None, "no variance in either profile");
        assert_eq!(ink.ink_left, ink.ink_right);
    }

    #[test]
    fn an_inverted_raster_has_almost_no_ssim() {
        let white = solid(16, 16, [255, 255, 255, 255]);
        let black = solid(16, 16, [0, 0, 0, 255]);
        let value = ssim(&white, &black).expect("same size");
        // With no variance in either window the structural term collapses to
        // C1/(L^2 + C1), which is about 1e-4, not 0.
        assert!(value < 0.001, "an inverted raster is not similar: {value}");
        let difference = pixel_difference(&white, &black).expect("same size");
        assert_eq!(difference.different, 256);
        assert_eq!(difference.different_beyond_noise, 256);
        assert_eq!(difference.bounds, Some((0, 0, 15, 15)));
        assert_eq!(difference.fraction, Some(1.0));
    }

    #[test]
    fn a_shifted_block_shows_up_in_the_row_profile_not_in_the_ink_total() {
        let mut shifted = solid(16, 16, [255, 255, 255, 255]);
        let reference = solid(16, 16, [255, 255, 255, 255]);
        for y in 8..12 {
            for x in 0..16 {
                let index = ((y * 16 + x) * 4) as usize;
                shifted.rgba[index..index + 4].copy_from_slice(&[0, 0, 0, 255]);
            }
        }
        let agreement = ink_agreement(&reference, &shifted, 128.0).expect("same size");
        assert_eq!(agreement.ink_left, 0.0);
        assert_eq!(agreement.ink_right, 64.0);
        assert_eq!(agreement.rows, None, "one profile is flat");

        let mut moved = reference.clone();
        for y in 4..8 {
            for x in 0..16 {
                let index = ((y * 16 + x) * 4) as usize;
                moved.rgba[index..index + 4].copy_from_slice(&[0, 0, 0, 255]);
            }
        }
        let agreement = ink_agreement(&moved, &shifted, 128.0).expect("same size");
        assert!(
            (agreement.rows.unwrap() + 1.0 / 3.0).abs() < 1e-9,
            "a four-row shift collapses the profile correlation: {:?}",
            agreement.rows
        );
        assert_eq!(
            agreement.columns, None,
            "every column holds the same ink, so the column profile has no variance"
        );
    }

    #[test]
    fn regions_report_what_was_drawn_and_are_clamped_to_the_raster() {
        let raster = half(16, 8, [0, 0, 0, 255], [255, 255, 255, 255]);
        let dark = region_mean(&raster, Region { x: 0, y: 0, width: 8, height: 8 }).expect("region");
        assert_eq!(dark.red, 0.0);
        assert_eq!(dark.darkness, 255.0);
        let light =
            region_mean(&raster, Region { x: 8, y: 0, width: 8, height: 8 }).expect("region");
        assert_eq!(light.red, 255.0);
        assert_eq!(light.darkness, 0.0);

        let clamped =
            Region::from_box(10.0, 0.0, 100.0, 100.0, &raster).expect("a partial box is usable");
        assert_eq!((clamped.x, clamped.width), (10, 6));

        assert_eq!(Region::from_box(20.0, 0.0, 4.0, 4.0, &raster), None);
        assert_eq!(Region::from_box(f64::NAN, 0.0, 4.0, 4.0, &raster), None);
        assert_eq!(
            Region::from_box(0.0, 0.0, 525.0, 0.0, &raster),
            None,
            "a zero-height box has no region, and a one-pixel slice is not it"
        );

        assert_eq!(region_ink(&raster, Region { x: 0, y: 0, width: 8, height: 8 }, 128.0), Some(1.0));
        assert_eq!(region_ink(&raster, Region { x: 8, y: 0, width: 8, height: 8 }, 128.0), Some(0.0));
        assert_eq!(
            region_difference(&raster, &raster, Region { x: 0, y: 0, width: 16, height: 8 }),
            Some(0.0)
        );
    }

    #[test]
    fn compositing_over_white_only_changes_the_transparent_pixels() {
        let mut raster = solid(2, 2, [0, 0, 0, 0]);
        // One opaque red pixel stays red; the rest become white.
        raster.rgba[0..4].copy_from_slice(&[255, 0, 0, 255]);
        assert_eq!(transparent_pixels(&raster), 3);
        let white = over_white(&raster);
        assert_eq!(transparent_pixels(&white), 0);
        assert_eq!(&white.rgba[0..4], &[255, 0, 0, 255]);
        assert_eq!(&white.rgba[4..8], &[255, 255, 255, 255]);

        // Half-transparent black over white is mid grey.
        let mut half = solid(1, 1, [0, 0, 0, 128]);
        half.rgba[3] = 128;
        let composited = over_white(&half);
        assert_eq!(composited.rgba[0], 127);
    }

    #[test]
    fn the_difference_image_is_amplified_and_opaque() {
        let a = solid(2, 2, [100, 100, 100, 255]);
        let b = solid(2, 2, [104, 100, 100, 255]);
        let diff = difference_image(&a, &b).expect("same size");
        assert_eq!(&diff.rgba[0..4], &[16, 0, 0, 255]);
    }

    #[test]
    fn different_sizes_are_an_error_not_a_guess() {
        let a = solid(2, 2, [0, 0, 0, 255]);
        let b = solid(3, 2, [0, 0, 0, 255]);
        assert!(pixel_difference(&a, &b).is_err());
        assert!(ssim(&a, &b).is_err());
        assert!(ink_agreement(&a, &b, 128.0).is_err());
        assert!(difference_image(&a, &b).is_err());
    }
}
