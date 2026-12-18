cmake_minimum_required(VERSION 3.20)
project(nm_tailscale_plasma VERSION 0.3.0 LANGUAGES CXX)
set(CMAKE_CXX_STANDARD 20)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_AUTOMOC ON)
find_package(Qt6 REQUIRED COMPONENTS Core Widgets)
find_package(KF6CoreAddons REQUIRED)
find_package(KF6WidgetsAddons REQUIRED)
find_package(KF6NetworkManagerQt REQUIRED)
find_package(PkgConfig REQUIRED)
pkg_check_modules(LIBNM REQUIRED IMPORTED_TARGET libnm)
if(NOT EXISTS "${PLASMA_NM_SOURCE}/libs/editor/vpnuiplugin.h")
    message(FATAL_ERROR "Unsupported plasma-nm source layout: ${PLASMA_NM_SOURCE}")
endif()
if(NOT EXISTS "${PLASMA_NM_SOURCE}/libs/editor/widgets/settingwidget.h")
    message(FATAL_ERROR "Unsupported plasma-nm SettingWidget layout")
endif()
find_library(EDITOR_LIB NAMES plasmanm_editor PATHS "${PLASMA_NM_LIBDIR}" NO_DEFAULT_PATH REQUIRED)
# The upstream generated export header is not installed with private headers.
# Only import visibility is needed by external modules on Linux.
file(WRITE "${CMAKE_CURRENT_BINARY_DIR}/plasmanm_editor_export.h"
  "#pragma once\n#include <QtCore/qglobal.h>\n#define PLASMANM_EDITOR_EXPORT Q_DECL_IMPORT\n")
add_library(plasmanetworkmanagement_tailscaleui MODULE tailscaleui.cpp)
target_include_directories(plasmanetworkmanagement_tailscaleui PRIVATE
    "${PLASMA_NM_SOURCE}/libs/editor"
    "${PLASMA_NM_SOURCE}/libs/editor/widgets"
    "${PLASMA_NM_SOURCE}/libs"
    "${CMAKE_CURRENT_BINARY_DIR}")
target_link_libraries(plasmanetworkmanagement_tailscaleui PRIVATE
    "${EDITOR_LIB}" KF6::CoreAddons KF6::WidgetsAddons KF6::NetworkManagerQt Qt6::Widgets PkgConfig::LIBNM)
target_link_options(plasmanetworkmanagement_tailscaleui PRIVATE "-Wl,--no-undefined")
if(NOT DEFINED QT_PLUGIN_DIR)
    message(FATAL_ERROR "Set QT_PLUGIN_DIR to the Qt plugin prefix, e.g. lib/qt-6/plugins")
endif()
install(TARGETS plasmanetworkmanagement_tailscaleui LIBRARY DESTINATION "${QT_PLUGIN_DIR}/plasma/network/vpn")
include(CTest)
if(BUILD_TESTING)
    add_executable(plugin-load-test plugin-load-test.cpp)
    target_include_directories(plugin-load-test PRIVATE
        "${PLASMA_NM_SOURCE}/libs/editor"
        "${PLASMA_NM_SOURCE}/libs/editor/widgets"
        "${PLASMA_NM_SOURCE}/libs"
        "${CMAKE_CURRENT_BINARY_DIR}")
    target_link_libraries(plugin-load-test PRIVATE
        "${EDITOR_LIB}" KF6::CoreAddons KF6::WidgetsAddons KF6::NetworkManagerQt Qt6::Widgets PkgConfig::LIBNM)
    add_test(NAME load-vpn-module COMMAND plugin-load-test "$<TARGET_FILE:plasmanetworkmanagement_tailscaleui>")
    set_tests_properties(load-vpn-module PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen")
endif()
