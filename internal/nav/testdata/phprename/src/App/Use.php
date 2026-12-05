<?php

namespace App;

use Shop\Cart;
use Shop\Cart as Basket;

function run(): void
{
    $a = new Cart();
    $b = new Basket();
    $c = new cart();
    $a->ADD('x');
    $b->add('y');
    class_exists('Shop\Cart');
}
