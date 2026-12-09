import { createContext, type ComponentType } from 'react'
import type { GlassPopup } from './glass-popup'

// Lightweight decoupled context + anchor registry so GlassButtonGroup can cooperate
// with GlassPopup when GlassPopup is mounted without statically bundling the 94KB
// glass-popup implementation into pages that never use popups.
export const GlassPopupContext = createContext<GlassPopup | null>(null)

export const GlassPopupAnchorRegistry: {
  current: ComponentType<{ popup: GlassPopup }> | null
} = {
  current: null,
}

export function registerGlassPopupAnchor(anchor: ComponentType<{ popup: GlassPopup }>): void {
  GlassPopupAnchorRegistry.current = anchor
}
