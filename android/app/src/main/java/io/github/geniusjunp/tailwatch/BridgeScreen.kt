package io.github.geniusjunp.tailwatch

import android.text.format.Formatter
import androidx.annotation.StringRes
import androidx.annotation.DrawableRes
import androidx.compose.foundation.gestures.Orientation
import androidx.compose.foundation.gestures.scrollable
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberOverscrollEffect
import androidx.compose.ui.res.painterResource
import androidx.wear.compose.material3.Icon
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicText
import androidx.compose.foundation.text.TextAutoSize
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Shape
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.TextUnit
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.wear.compose.foundation.lazy.TransformingLazyColumn
import androidx.wear.compose.foundation.lazy.TransformingLazyColumnItemScope
import androidx.wear.compose.foundation.lazy.rememberTransformingLazyColumnState
import androidx.wear.compose.material3.AppScaffold
import androidx.wear.compose.material3.ButtonDefaults
import androidx.wear.compose.material3.Card
import androidx.wear.compose.material3.CardDefaults
import androidx.wear.compose.material3.EdgeButton
import androidx.wear.compose.material3.EdgeButtonDefaults
import androidx.wear.compose.material3.EdgeButtonSize
import androidx.wear.compose.material3.ListHeader
import androidx.wear.compose.material3.LocalContentColor
import androidx.wear.compose.material3.ListHeaderDefaults
import androidx.wear.compose.material3.MaterialTheme
import androidx.wear.compose.material3.OutlinedCard
import androidx.wear.compose.material3.ScreenScaffold
import androidx.wear.compose.material3.SurfaceTransformation
import androidx.wear.compose.material3.Text
import androidx.wear.compose.material3.TitleCard
import androidx.wear.compose.material3.lazy.TransformationSpec
import androidx.wear.compose.material3.lazy.rememberTransformationSpec
import androidx.wear.compose.material3.lazy.transformedHeight
import androidx.wear.compose.ui.tooling.preview.WearPreviewDevices
import androidx.wear.compose.ui.tooling.preview.WearPreviewFontScales
import io.github.geniusjunp.tailwatch.tsbridge.Tsbridge
import java.util.Locale

@StringRes
fun stateLabelRes(state: String): Int = when (state) {
    Tsbridge.StateRunning -> R.string.state_running
    Tsbridge.StateStarting -> R.string.state_starting
    Tsbridge.StateNeedsLogin -> R.string.state_needs_login
    Tsbridge.StateNeedsApproval -> R.string.state_needs_approval
    Tsbridge.StateTailscaleStopped -> R.string.state_tailscale_stopped
    Tsbridge.StateError -> R.string.state_error
    Tsbridge.StateStopped -> R.string.state_stopped
    else -> R.string.state_unknown
}

@Composable
fun BridgeScreen(status: BridgeStatus, onToggle: () -> Unit) {
    // The stopped and active screens have different items, so each gets its own scroll state and opens at
    // the top; a shared state would keep its anchor item index across the switch.
    key(status.isActive) { BridgeList(status, onToggle) }
}

@Composable
private fun BridgeList(status: BridgeStatus, onToggle: () -> Unit) {
    val listState = rememberTransformingLazyColumnState()
    val spec = rememberTransformationSpec()
    val colors = MaterialTheme.colorScheme

    ScreenScaffold(
        scrollState = listState,
        edgeButton = {
            EdgeButton(
                onClick = onToggle,
                buttonSize = EdgeButtonSize.ExtraSmall,
                // Lets a scroll that starts on the button move the list, as in the androidx ScaffoldSample.
                modifier = Modifier.scrollable(
                    listState,
                    orientation = Orientation.Vertical,
                    reverseDirection = true,
                    overscrollEffect = rememberOverscrollEffect(),
                ),
                colors = if (status.isActive) {
                    ButtonDefaults.buttonColors(
                        containerColor = colors.errorContainer,
                        contentColor = colors.onErrorContainer,
                    )
                } else {
                    ButtonDefaults.buttonColors()
                },
            ) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Icon(
                        painter = painterResource(if (status.isActive) R.drawable.ic_stop else R.drawable.ic_play_arrow),
                        contentDescription = null,
                        modifier = Modifier.size(EdgeButtonDefaults.iconSizeFor(EdgeButtonSize.ExtraSmall)),
                    )
                    Spacer(Modifier.width(4.dp))
                    Text(stringResource(if (status.isActive) R.string.action_stop else R.string.action_start))
                }
            }
        },
    ) { contentPadding ->
        TransformingLazyColumn(state = listState, contentPadding = contentPadding) {
            item { StateHeader(status.state, spec) }
            if (status.isActive) {
                item { Identity(status, spec) }
            }
            if (status.state == Tsbridge.StateStopped) {
                item {
                    Text(
                        text = stringResource(R.string.description_stopped),
                        style = MaterialTheme.typography.bodySmall,
                        color = colors.onSurfaceVariant,
                        textAlign = TextAlign.Center,
                        modifier = Modifier.fillMaxWidth().contentTransformation(this, spec),
                    )
                }
            }
            if (status.state == Tsbridge.StateNeedsLogin && status.authUrl.isNotEmpty()) {
                item {
                    MessageCard(
                        label = R.string.label_login_url,
                        text = status.authUrl,
                        container = colors.tertiaryContainer,
                        content = colors.onTertiaryContainer,
                        spec = spec,
                    )
                }
            }
            if (status.lastError.isNotEmpty()) {
                item {
                    MessageCard(
                        label = R.string.state_error,
                        text = status.lastError,
                        container = colors.errorContainer,
                        content = colors.onErrorContainer,
                        spec = spec,
                    )
                }
            }
            if (status.isActive) {
                item { TrafficRow(status, spec) }
                item { ClientsCard(status.conns, spec) }
                item { NetworkCard(status, spec) }
            }
        }
    }
}

@Composable
private fun TransformingLazyColumnItemScope.StateHeader(state: String, spec: TransformationSpec) {
    val colors = MaterialTheme.colorScheme
    ListHeader(
        contentColor = when (state) {
            Tsbridge.StateRunning -> colors.primary
            Tsbridge.StateError -> colors.error
            Tsbridge.StateStopped -> colors.onSurfaceVariant
            else -> colors.tertiary
        },
        transformation = SurfaceTransformation(spec),
        modifier = Modifier
            .fillMaxWidth()
            .transformedHeight(this, spec)
            .minimumVerticalContentPadding(ListHeaderDefaults.minimumTopListContentPadding),
    ) {
        Text(stringResource(stateLabelRes(state)), textAlign = TextAlign.Center)
    }
}

/**
 * Hostname, tailnet name and the address to `adb connect`. Every line is always laid out (with a dash until
 * the value arrives) so the card keeps its height between Starting and Running; the list keeps its center
 * item in place, so a taller card here would push the header up.
 */
@Composable
private fun TransformingLazyColumnItemScope.Identity(status: BridgeStatus, spec: TransformationSpec) {
    val colors = MaterialTheme.colorScheme
    // Tapping the card shows values that do not fit on one line in full.
    var expanded by remember { mutableStateOf(false) }
    val lines = if (expanded) Int.MAX_VALUE else 1
    TitleCard(
        onClick = { expanded = !expanded },
        title = { Text(status.hostname.ifEmpty { PENDING_VALUE }, maxLines = lines, overflow = TextOverflow.Ellipsis) },
        colors = CardDefaults.cardColors(
            containerColor = colors.primaryContainer,
            contentColor = colors.onPrimaryContainer,
            titleColor = colors.onPrimaryContainer,
        ),
        transformation = SurfaceTransformation(spec),
        modifier = Modifier
            .fillMaxWidth()
            .transformedHeight(this, spec)
            .minimumVerticalContentPadding(CardDefaults.minimumVerticalListContentPadding),
        // TitleCard lays out subtitle after content, so the tailnet name goes in content above the address.
        content = {
            Column {
                Text(
                    text = status.tailnet.ifEmpty { PENDING_VALUE },
                    style = MaterialTheme.typography.bodySmall,
                    color = colors.onPrimaryContainer.copy(alpha = 0.8f),
                    maxLines = lines,
                    overflow = TextOverflow.Ellipsis,
                )
                FitText(
                    text = status.endpoint.ifEmpty { PENDING_VALUE },
                    style = MaterialTheme.typography.titleMedium,
                    minFontSize = ESSENTIAL_MIN_FONT_SIZE,
                    color = colors.onPrimaryContainer,
                )
            }
        },
    )
}

/** Transformation for a plain (non-surface) list item, which only has content to fade and scale. */
private fun Modifier.contentTransformation(scope: TransformingLazyColumnItemScope, spec: TransformationSpec): Modifier =
    with(scope) {
        this@contentTransformation
            .transformedHeight(this, spec)
            .graphicsLayer { with(spec) { applyContentTransformation(scrollProgress) } }
    }

@Composable
private fun TransformingLazyColumnItemScope.MessageCard(
    @StringRes label: Int,
    text: String,
    container: Color,
    content: Color,
    spec: TransformationSpec,
) {
    Card(
        // Single-slot Card provides titleColor, not contentColor, to its content.
        colors = CardDefaults.cardColors(containerColor = container, titleColor = content),
        transformation = SurfaceTransformation(spec),
        modifier = Modifier
            .fillMaxWidth()
            .transformedHeight(this, spec)
            .minimumVerticalContentPadding(CardDefaults.minimumVerticalListContentPadding),
    ) {
        Text(stringResource(label), style = MaterialTheme.typography.labelMedium)
        Text(text, style = MaterialTheme.typography.bodySmall)
    }
}

@Composable
private fun TransformingLazyColumnItemScope.TrafficRow(status: BridgeStatus, spec: TransformationSpec) {
    val colors = MaterialTheme.colorScheme
    // Two cards share one list item, so the item-level container transformation is applied to the row,
    // as ComposeStarter does for its ButtonGroup.
    Row(
        horizontalArrangement = Arrangement.spacedBy(4.dp),
        modifier = Modifier
            .graphicsLayer { with(spec) { applyContainerTransformation(scrollProgress) } }
            .transformedHeight(this, spec)
            .minimumVerticalContentPadding(CardDefaults.minimumVerticalListContentPadding)
            .fillMaxWidth()
            .height(IntrinsicSize.Min),
    ) {
        TrafficCard(
            icon = R.drawable.ic_arrow_upward,
            label = R.string.label_tx,
            bitrate = status.txBitrate,
            bytes = status.txBytes,
            container = colors.tertiaryContainer,
            content = colors.onTertiaryContainer,
            shape = RoundedCornerShape(topStart = 26.dp, bottomStart = 26.dp, topEnd = 8.dp, bottomEnd = 8.dp),
        )
        TrafficCard(
            icon = R.drawable.ic_arrow_downward,
            label = R.string.label_rx,
            bitrate = status.rxBitrate,
            bytes = status.rxBytes,
            container = colors.secondaryContainer,
            content = colors.onSecondaryContainer,
            shape = RoundedCornerShape(topStart = 8.dp, bottomStart = 8.dp, topEnd = 26.dp, bottomEnd = 26.dp),
        )
    }
}

@Composable
private fun RowScope.TrafficCard(
    @DrawableRes icon: Int,
    @StringRes label: Int,
    bitrate: Long,
    bytes: Long,
    container: Color,
    content: Color,
    shape: Shape,
) {
    val context = LocalContext.current
    Card(
        shape = shape,
        // Single-slot Card provides titleColor, not contentColor, to its content.
        colors = CardDefaults.cardColors(containerColor = container, titleColor = content),
        modifier = Modifier.weight(1f).fillMaxHeight(),
    ) {
        Column(horizontalAlignment = Alignment.CenterHorizontally, modifier = Modifier.fillMaxWidth()) {
            IconLabel(icon, label)
            BitrateText(bitrate, color = content)
            Text(
                text = Formatter.formatShortFileSize(context, bytes),
                style = MaterialTheme.typography.bodyExtraSmall,
                color = content.copy(alpha = 0.8f),
                maxLines = 1,
            )
        }
    }
}

/**
 * Bitrate as a large number with a small unit on one line. The value changes every second, so only the
 * number scales (down to the essential minimum) to fit the half-width card; the unit stays at labelSmall
 * and the line height stays fixed, so the card does not change height as the value changes.
 */
@Composable
private fun BitrateText(bitsPerSecond: Long, color: Color) {
    val (value, unit) = formatBitrate(bitsPerSecond)
    val style = MaterialTheme.typography.labelLarge
    val unitStyle = MaterialTheme.typography.labelSmall
    BasicText(
        text = buildAnnotatedString {
            append(value)
            withStyle(SpanStyle(fontSize = unitStyle.fontSize)) { append(" $unit") }
        },
        style = style.copy(color = color, textAlign = TextAlign.Center, fontFeatureSettings = "tnum"),
        maxLines = 1,
        autoSize = TextAutoSize.StepBased(minFontSize = ESSENTIAL_MIN_FONT_SIZE, maxFontSize = style.fontSize),
        modifier = Modifier.fillMaxWidth(),
    )
}

@Composable
private fun TransformingLazyColumnItemScope.ClientsCard(conns: List<PeerConn>, spec: TransformationSpec) {
    val colors = MaterialTheme.colorScheme
    val active = conns.isNotEmpty()
    // Tapping the card shows peer names that do not fit on one line in full.
    var expanded by remember { mutableStateOf(false) }
    TitleCard(
        onClick = { expanded = !expanded },
        // The count sits in the title row because TitleCard moves time above the title when content is null.
        title = {
            IconLabel(R.drawable.ic_devices, R.string.label_clients, Modifier.weight(1f).align(Alignment.CenterVertically))
            Text(
                text = conns.size.toString(),
                style = MaterialTheme.typography.labelMedium,
                color = if (active) colors.onPrimary else colors.onSurfaceVariant,
                modifier = Modifier
                    .align(Alignment.CenterVertically)
                    .clip(CircleShape)
                    .background(if (active) colors.primary else colors.surfaceContainerHigh)
                    .padding(horizontal = 8.dp),
            )
        },
        transformation = SurfaceTransformation(spec),
        modifier = Modifier
            .fillMaxWidth()
            .transformedHeight(this, spec)
            .minimumVerticalContentPadding(CardDefaults.minimumVerticalListContentPadding),
        content = if (active) {
            {
                Column {
                    conns.forEach { conn ->
                        Row(
                            horizontalArrangement = Arrangement.SpaceBetween,
                            verticalAlignment = Alignment.CenterVertically,
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Text(
                                text = conn.peer.ifEmpty { "…" },
                                style = MaterialTheme.typography.bodySmall,
                                maxLines = if (expanded) Int.MAX_VALUE else 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f, fill = false),
                            )
                            Text(
                                text = conn.path,
                                style = MaterialTheme.typography.labelSmall,
                                // A direct path is the expected case; relayed paths stand out in the tertiary color.
                                color = if (conn.path == Tsbridge.PathDirect) colors.primary else colors.tertiary,
                                maxLines = 1,
                                modifier = Modifier.padding(start = 6.dp),
                            )
                        }
                    }
                }
            }
        } else {
            null
        },
    )
}

@Composable
private fun TransformingLazyColumnItemScope.NetworkCard(status: BridgeStatus, spec: TransformationSpec) {
    OutlinedCard(
        // The default 1dp hairline shows stair-stepping on the curved corners of the OLED panel.
        border = CardDefaults.outlinedCardBorder(borderWidth = 2.dp),
        transformation = SurfaceTransformation(spec),
        modifier = Modifier
            .fillMaxWidth()
            .transformedHeight(this, spec)
            .minimumVerticalContentPadding(CardDefaults.minimumVerticalListContentPadding),
    ) {
        KeyValue(R.string.label_derp, status.homeDerp)
        KeyValue(R.string.label_iface, status.iface)
        if (status.ipv6.isNotEmpty()) {
            Label(R.string.label_ipv6, modifier = Modifier.padding(top = 2.dp))
            FitText(status.ipv6, MaterialTheme.typography.bodySmall, SUPPLEMENTARY_MIN_FONT_SIZE)
        }
    }
}

/**
 * Address text that shrinks to fit on one line, down to [minFontSize]. When it still overflows at that size
 * (small screens or large font scales), it wraps instead of going below the minimum text size.
 */
@Composable
private fun FitText(
    text: String,
    style: TextStyle,
    minFontSize: TextUnit,
    color: Color = LocalContentColor.current,
    textAlign: TextAlign = TextAlign.Start,
) {
    var wrap by remember(text) { mutableStateOf(false) }
    BasicText(
        // When wrapping, a zero-width space after each ':' lets the line break between address groups.
        text = if (wrap) text.replace(":", ":\u200B") else text,
        // BasicText does not read LocalContentColor, so the color is passed explicitly.
        style = style.copy(color = color, textAlign = textAlign, fontFeatureSettings = "tnum"),
        maxLines = if (wrap) Int.MAX_VALUE else 1,
        autoSize = if (wrap) null else TextAutoSize.StepBased(minFontSize = minFontSize, maxFontSize = style.fontSize),
        onTextLayout = { if (!wrap && it.hasVisualOverflow) wrap = true },
        modifier = Modifier.fillMaxWidth(),
    )
}

@Composable
private fun IconLabel(@DrawableRes icon: Int, @StringRes text: Int, modifier: Modifier = Modifier) {
    Row(verticalAlignment = Alignment.CenterVertically, modifier = modifier) {
        Icon(painterResource(icon), contentDescription = null, modifier = Modifier.size(14.dp))
        Spacer(Modifier.width(3.dp))
        Text(stringResource(text), style = MaterialTheme.typography.labelSmall, maxLines = 1)
    }
}

@Composable
private fun Label(@StringRes text: Int, modifier: Modifier = Modifier) {
    Text(
        text = stringResource(text),
        style = MaterialTheme.typography.labelSmall,
        color = MaterialTheme.colorScheme.onSurfaceVariant,
        modifier = modifier,
    )
}

/** Label and value on one row; the value keeps its full width and the label is the one that gets ellipsized. */
@Composable
private fun KeyValue(@StringRes label: Int, value: String) {
    Row(
        horizontalArrangement = Arrangement.SpaceBetween,
        verticalAlignment = Alignment.CenterVertically,
        modifier = Modifier.fillMaxWidth(),
    ) {
        Text(
            text = stringResource(label),
            style = MaterialTheme.typography.labelSmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier.weight(1f),
        )
        Text(
            text = value.ifEmpty { PENDING_VALUE },
            style = MaterialTheme.typography.bodySmall,
            maxLines = 1,
            modifier = Modifier.padding(start = 8.dp),
        )
    }
}

private const val PENDING_VALUE = "—"

// Wear app quality guideline WO-V14: 12sp for essential text, 10sp for non-essential text.
private val ESSENTIAL_MIN_FONT_SIZE = 12.sp
private val SUPPLEMENTARY_MIN_FONT_SIZE = 10.sp

/** Splits a bitrate into at most three significant digits and its unit, e.g. ("5.3", "Mb/s"). */
private fun formatBitrate(bitsPerSecond: Long): Pair<String, String> {
    val units = listOf("b/s", "kb/s", "Mb/s", "Gb/s")
    var value = bitsPerSecond.toDouble()
    var unit = 0
    // 999.5 and up would round to four digits, so it moves to the next unit.
    while (value >= 999.5 && unit < units.lastIndex) {
        value /= 1000
        unit++
    }
    val digits = if (unit == 0 || value >= 99.95) "%.0f" else "%.1f"
    return String.format(Locale.ROOT, digits, value) to units[unit]
}

private val PREVIEW_RUNNING = BridgeStatus(
    state = Tsbridge.StateRunning,
    hostname = "pixel-watch-5",
    tailnet = "example.ts.net",
    endpoint = "100.64.0.1:5555",
    ipv6 = "fd7a:115c:a1e0::1",
    homeDerp = "Tokyo",
    iface = "wlan0",
    conns = listOf(PeerConn("laptop", Tsbridge.PathDirect), PeerConn("desktop", "DERP Tokyo")),
    txBytes = 12_400_000,
    rxBytes = 310_000,
    txBitrate = 8_400_000,
    rxBitrate = 96_000,
)

@WearPreviewDevices
@WearPreviewFontScales
@Composable
private fun RunningPreview() {
    MaterialTheme { AppScaffold { BridgeScreen(PREVIEW_RUNNING, onToggle = {}) } }
}

@WearPreviewDevices
@Composable
private fun ErrorPreview() {
    MaterialTheme {
        AppScaffold {
            BridgeScreen(
                BridgeStatus(state = Tsbridge.StateError, lastError = "tsnet: listen tcp :5555: address already in use"),
                onToggle = {},
            )
        }
    }
}
