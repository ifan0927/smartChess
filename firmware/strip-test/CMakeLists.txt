cmake_minimum_required(VERSION 3.16)

set(EXTRA_COMPONENT_DIRS "../components/sensor_strip")
set(COMPONENTS main)
include($ENV{IDF_PATH}/tools/cmake/project.cmake)
project(strip-test)
