//  BlackWaterApp.swift
//
//  The container app shows the dashboard (DashboardView) and holds the Mac
//  server settings (ContentView). Saving messages happens in
//  BlackWaterShareExtension.

import SwiftUI

@main
struct BlackWaterApp: App {
    var body: some Scene {
        WindowGroup {
            DashboardView()
        }
    }
}
