cmake_minimum_required(VERSION 3.16)

set(EXTRA_COMPONENT_DIRS "../components/board_link" "../components/lights" "../components/sensor_strip" "../components/sound")
set(COMPONENTS main)
include($ENV{IDF_PATH}/tools/cmake/project.cmake)
set(PROJECT_VER "0.4.0")
project(board)
