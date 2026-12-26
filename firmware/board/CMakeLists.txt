cmake_minimum_required(VERSION 3.16)

set(EXTRA_COMPONENT_DIRS "../components/board_link" "../components/sensor_strip")
set(COMPONENTS main)
include($ENV{IDF_PATH}/tools/cmake/project.cmake)
set(PROJECT_VER "0.1.0")
project(board)
